package main_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/container"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/manifestgen/manifestmock"
	"github.com/osbuild/image-builder/pkg/osbuild/manifesttest"
	"github.com/osbuild/image-builder/pkg/progress"
	"github.com/osbuild/image-builder/pkg/rpmmd"
	testrepos "github.com/osbuild/image-builder/test/data/repositories"

	main "github.com/osbuild/image-builder/cmd/image-builder"
	"github.com/osbuild/image-builder/internal/testutil"
	"github.com/osbuild/image-builder/pkg/arch"
)

func assertJsonContains(t *testing.T, jsonInput, searchTerm string) {
	t.Helper()

	var compactJson bytes.Buffer
	err := json.Compact(&compactJson, []byte(jsonInput))
	require.NoError(t, err)
	assert.Contains(t, compactJson.String(), searchTerm)
}

func TestListImagesNoArguments(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, args := range [][]string{nil, []string{"--format=text"}} {
		restore = main.MockOsArgs(append([]string{"list"}, args...))
		defer restore()

		var fakeStdout bytes.Buffer
		restore = main.MockOsStdout(&fakeStdout)
		defer restore()

		err := main.Run()
		assert.NoError(t, err)
		// we expect at least this canary
		assert.Contains(t, fakeStdout.String(), "rhel-10.0 type:qcow2 arch:x86_64\n")
		// output is sorted, i.e. 8.8 comes before 8.10
		assert.Regexp(t, `(?ms)rhel-8.8.*rhel-8.10`, fakeStdout.String())
	}
}

func TestListImagesNoArgsOutputJSON(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{"list", "--format=json"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)

	// smoke test only, we expect valid json and at least the
	// distro/arch/image_type keys in the json
	var jo []map[string]any
	err = json.Unmarshal(fakeStdout.Bytes(), &jo)
	assert.NoError(t, err)
	res := jo[0]
	for _, key := range []string{"distro", "arch", "image_type"} {
		assert.NotNil(t, res[key])
	}
}

func TestListImagesFilteringSmoke(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{"list", "--filter=centos*"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)
	// we have centos
	assert.Contains(t, fakeStdout.String(), "centos-9 type:qcow2 arch:x86_64\n")
	// but not rhel
	assert.NotContains(t, fakeStdout.String(), "rhel")
}

func TestBadCmdErrorsNoExtraCobraNoise(t *testing.T) {
	var fakeStderr bytes.Buffer
	restore := main.MockOsStderr(&fakeStderr)
	defer restore()

	restore = main.MockOsArgs([]string{"bad-command"})
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, `unknown command "bad-command" for "image-builder"`)
	// no extra output from cobra
	assert.Equal(t, "", fakeStderr.String())
}

func TestListImagesErrorsOnExtraArgs(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs(append([]string{"list"}, "extra-arg"))
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, `unknown command "extra-arg" for "image-builder list"`)
}

func TestBootcTargetRefRequiresBootcRef(t *testing.T) {
	restore := main.MockOsArgs([]string{"manifest", "qcow2", "--bootc-target-ref=example.com/os:latest"})
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, "cannot use --bootc-target-ref without --bootc-ref")
}

func TestBootcAnacondaIsoNotSupportedForImageBuilder(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs(append([]string{"manifest"}, "anaconda-iso", "--bootc-ref=example.com/cnt"))
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, `image type bootc "anaconda-iso" is not supported with image-builder, please consider switching to "bootc-installer" or use bootc-image-builder`)
}

func TestBootcIsoNotSupportedForImageBuilder(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs(append([]string{"manifest"}, "iso", "--bootc-ref=example.com/cnt"))
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, `image type bootc "iso" is not supported with image-builder, please consider switching to "bootc-installer" or use bootc-image-builder`)
}

func hasDepsolveDnf() bool {
	// XXX: expose images/pkg/depsolve:findDepsolveDnf()
	_, err := os.Stat("/usr/libexec/osbuild-depsolve-dnf")
	return err == nil
}

var testBlueprint = `
[[containers]]
source = "registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/fedora-minimal"

[[customizations.user]]
name = "alice"

[[customizations.disk.partitions]]
type = "lvm"
name = "mainvg"
minsize = "20 GiB"
`

func makeTestBlueprint(t *testing.T, testBlueprint string) string {
	tmpdir := t.TempDir()
	blueprintPath := filepath.Join(tmpdir, "blueprint.toml")
	err := os.WriteFile(blueprintPath, []byte(testBlueprint), 0600)
	assert.NoError(t, err)
	return blueprintPath
}

// XXX: move to pytest like bib maybe?
func TestManifestIntegrationSmoke(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, useLibrepo := range []bool{false, true} {
		t.Run(fmt.Sprintf("use-librepo: %v", useLibrepo), func(t *testing.T) {
			restore = main.MockOsArgs([]string{
				"manifest",
				"qcow2",
				"--arch=x86_64",
				"--distro=centos-9",
				fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
				fmt.Sprintf("--use-librepo=%v", useLibrepo),
			})
			defer restore()

			var fakeStdout bytes.Buffer
			restore = main.MockOsStdout(&fakeStdout)
			defer restore()

			err := main.Run()
			require.NoError(t, err)

			pipelineNames, err := manifesttest.PipelineNamesFrom(fakeStdout.Bytes())
			require.NoError(t, err)
			assert.Contains(t, pipelineNames, "qcow2")

			// ensure the manifest is pretty printed
			prettyHeader := "{\n    \"version\": \"2\""
			assert.Equal(t, prettyHeader, fakeStdout.String()[:len(prettyHeader)])

			// XXX: provide helpers in manifesttest to extract this in a nicer way
			assertJsonContains(t, fakeStdout.String(), `{"type":"org.osbuild.users","options":{"users":{"alice":{}}}}`)
			assertJsonContains(t, fakeStdout.String(), `"image":{"name":"resolved-cnt-registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/fedora-minimal"`)

			assert.Equal(t, strings.Contains(fakeStdout.String(), "org.osbuild.librepo"), useLibrepo)
		})
	}
}

func TestManifestInvalidOutputDirTemplate(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()
	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()
	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()
	restore = main.MockOsArgs([]string{
		"manifest",
		"qcow2",
		"--arch=x86_64",
		"--distro=centos-9",
		"--output-dir", "{{",
	})
	defer restore()
	restore = main.MockOsStdout(&bytes.Buffer{})
	defer restore()

	err := main.Run()
	require.ErrorContains(t, err, "invalid output template")
}

func TestManifestPartitioningMode(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()
	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()
	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, tc := range []struct {
		name      string
		blueprint string
		wantLVM   bool
		wantError string
	}{
		{name: "no customizations"},
		{name: "default", blueprint: "[customizations]\n[[customizations.filesystem]]\nmountpoint = '/var/log'\nminsize = '1 GiB'\n", wantLVM: true},
		{name: "raw", blueprint: "[customizations]\npartitioning_mode = 'raw'\n[[customizations.filesystem]]\nmountpoint = '/var/log'\nminsize = '1 GiB'\n"},
		{name: "lvm", blueprint: "[customizations]\npartitioning_mode = 'lvm'\n", wantLVM: true},
		{name: "invalid", blueprint: "[customizations]\npartitioning_mode = 'bogus'\n", wantError: "invalid partitioning mode 'bogus'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			restore := main.MockOsArgs([]string{
				"manifest", "qcow2", "--arch=x86_64", "--distro=centos-10",
				"--blueprint=" + makeTestBlueprint(t, tc.blueprint),
			})
			defer restore()
			var output bytes.Buffer
			restore = main.MockOsStdout(&output)
			defer restore()

			err := main.Run()
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantLVM, strings.Contains(output.String(), "org.osbuild.lvm2.create"))
		})
	}
}

func TestManifestIntegrationAutoDetectDistro(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockDistroGetHostDistroName(func() (string, error) {
		return "centos-9", nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{
		"manifest",
		"qcow2",
		"--arch=x86_64",
		fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	var fakeStderr bytes.Buffer
	restore = main.MockOsStderr(&fakeStderr)
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	pipelineNames, err := manifesttest.PipelineNamesFrom(fakeStdout.Bytes())
	require.NoError(t, err)
	assert.Contains(t, pipelineNames, "qcow2")
	assert.Contains(t, fakeStderr.String(), `No distro name specified, selecting "centos-9" based on host`)
}

func TestManifestIntegrationCrossArch(t *testing.T) {
	if testing.Short() {
		t.Skip("manifest generation takes a while")
	}
	if !hasDepsolveDnf() {
		t.Skip("no osbuild-depsolve-dnf binary found")
	}

	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{
		"manifest",
		"tar",
		"--distro", "centos-9",
		"--arch", "s390x",
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)

	pipelineNames, err := manifesttest.PipelineNamesFrom(fakeStdout.Bytes())
	assert.NoError(t, err)
	assert.Contains(t, pipelineNames, "archive")

	// XXX: provide helpers in manifesttest to extract this in a nicer way
	assert.Contains(t, fakeStdout.String(), `.el9.s390x.rpm`)
}

func TestManifestIntegrationOstreeSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("manifest generation takes a while")
	}
	if !hasDepsolveDnf() {
		t.Skip("no osbuild-depsolve-dnf binary found")
	}

	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	// we cannot hit ostree.f.o directly, we need to go via the mirrorlist
	resp, err := http.Get("https://ostree.fedoraproject.org/iot/mirrorlist")
	assert.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	body, err := io.ReadAll(resp.Body)
	assert.NoError(t, err)
	restore = main.MockOsArgs([]string{
		"manifest",
		"iot-raw-xz",
		"--arch=x86_64",
		"--distro=fedora-45",
		"--ostree-url=" + strings.SplitN(string(body), "\n", 2)[0],
		"--ostree-ref=fedora/stable/x86_64/iot",
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err = main.Run()
	assert.NoError(t, err)

	pipelineNames, err := manifesttest.PipelineNamesFrom(fakeStdout.Bytes())
	assert.NoError(t, err)
	assert.Contains(t, pipelineNames, "ostree-deployment")

	// XXX: provide helpers in manifesttest to extract this in a nicer way
	assertJsonContains(t, fakeStdout.String(), `{"type":"org.osbuild.ostree.init-fs"`)
}

func TestManifestIntegrationOstreeSmokeErrors(t *testing.T) {
	if testing.Short() {
		t.Skip("manifest generation takes a while")
	}

	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	baseArgs := []string{
		"manifest",
		"--arch=x86_64",
		"--distro=centos-9",
	}

	for _, tc := range []struct {
		extraArgs   []string
		expectedErr string
	}{
		{
			[]string{"edge-ami"},
			`options validation failed for image type "edge-ami": ostree.url: required, there is no default available`,
		},
		{
			[]string{"qcow2", "--ostree-url=http://example.com/"},
			`OSTree is not supported for "qcow2"`,
		},
	} {
		args := append(baseArgs, tc.extraArgs...)
		restore = main.MockOsArgs(args)
		defer restore()

		var fakeStdout bytes.Buffer
		restore = main.MockOsStdout(&fakeStdout)
		defer restore()

		err := main.Run()
		assert.EqualError(t, err, tc.expectedErr)
	}
}

// this is needed because images currently hardcodes the artifact filenames
// so we need to faithfully reproduce this in our tests. see images PR#1039
// for an alternative way that would make this unneeded.
func makeFakeOsbuildScript() string {
	return `
cat - > "$0".stdin

output_dir=""
export=""
format=""
store=""

while [[ $# -gt 0 ]]; do
  key="$1"
  case $key in
    --version)
      echo 'osbuild 42'
      exit 0
      ;;
    --output-directory)
      output_dir="$2"
      shift 2
      ;;
    --export)
      export="$2"
      shift 2
      ;;
    --json)
      format="json"
      shift 1
      ;;
    --store)
      store="$2"
      shift 2
      ;;
    *)
      shift 1
  esac
done

mkdir -p "$output_dir/$export"
if [[ $export != "" ]]; then
  case $export in
    qcow2)
      echo "fake-img-qcow2" > "$output_dir/$export/disk.qcow2"
      ;;
    image)
      echo "fake-img-raw" > "$output_dir/$export/image.raw"
      ;;
    *)
      echo "Unknown export: $1 - add to testscript"
      exit 1
      ;;
  esac
fi
if [ "$format" = "json" ]; then
  echo '{"message": "hai"}' >&3
  echo '{"success": true}'
fi

if [[ "$store" != "" ]]; then
  mkdir -p "$store" "$store"/{objects,sources,stage,tmp}
  touch "$store"/{CACHEDIR.TAG,store.info,store.size}
fi
`
}

func TestBuildIntegrationHappy(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	tmpdir := t.TempDir()
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
		"--distro", "centos-9",
		"--cache", tmpdir,
	})
	defer restore()

	script := makeFakeOsbuildScript()
	fakeOsbuildCmd := testutil.MockCommand(t, "osbuild", script)

	var err error
	// run inside the tmpdir to validate that the default output dir
	// creation works
	testutil.Chdir(t, tmpdir, func() {
		err = main.Run()
	})
	assert.NoError(t, err)

	currentArch := arch.Current().String()
	assert.Contains(t, fakeStdout.String(), fmt.Sprintf(`Image build successful: centos-9-qcow2-%s/centos-9-qcow2-%s.qcow2`, currentArch, currentArch))

	// ensure osbuild was run exactly one
	require.Equal(t, 1, len(fakeOsbuildCmd.CallArgsList()))
	osbuildCall := fakeOsbuildCmd.CallArgsList()[0]
	// --cache is passed correctly to osbuild
	storePos := slices.Index(osbuildCall, "--store")
	assert.True(t, storePos > -1)
	assert.Equal(t, tmpdir, osbuildCall[storePos+1])
	// and we passed the output dir
	outputDirPos := slices.Index(osbuildCall, "--output-directory")
	assert.True(t, outputDirPos > -1)
	assert.Equal(t, fmt.Sprintf("centos-9-qcow2-%s", currentArch), osbuildCall[outputDirPos+1])

	// ... and that the manifest passed to osbuild
	manifest, err := os.ReadFile(fakeOsbuildCmd.Path() + ".stdin")
	assert.NoError(t, err)
	// XXX: provide helpers in manifesttest to extract this in a nicer way
	assertJsonContains(t, string(manifest), `{"type":"org.osbuild.users","options":{"users":{"alice":{}}}}`)
	assertJsonContains(t, string(manifest), `"image":{"name":"resolved-cnt-registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/fedora-minimal"`)
}

func TestManifestSBOMFileNames(t *testing.T) {
	mockSBOMManifestGeneration(t)
	for _, imageType := range []string{"image-installer", "qcow2"} {
		t.Run(imageType, func(t *testing.T) {
			outputDir := t.TempDir()
			t.Cleanup(main.MockOsStdout(io.Discard))
			t.Cleanup(main.MockOsArgs([]string{
				"manifest", imageType, "--arch", "x86_64", "--distro", "centos-9",
				"--with-sbom", "--output-dir", outputDir,
			}))
			require.NoError(t, main.Run())
			basename := "centos-9-" + imageType + "-x86_64"
			want := []string{basename + ".image-os.spdx.json", basename + ".buildroot-build.spdx.json"}
			if imageType == "image-installer" {
				want = append(want, basename+".image-anaconda-tree.spdx.json")
			}
			assert.ElementsMatch(t, want, dirRelative(t, outputDir))
		})
	}
}

func mockSBOMManifestGeneration(t *testing.T) {
	t.Helper()
	t.Cleanup(main.MockManifestgenDepsolver(fakeDepsolve))
	t.Cleanup(main.MockManifestgenContainerResolver(fakeContainerResolver))
	t.Cleanup(main.MockNewRepoRegistry(testrepos.New))
}

func TestBuildIntegrationArgs(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	cacheDir := t.TempDir()
	currentArch := arch.Current().String()
	prefix := fmt.Sprintf("centos-9-qcow2-%s", currentArch)
	for _, tc := range []struct {
		args          []string
		expectedFiles []string
		expectedLog   string
	}{
		{
			nil,
			nil,
			"",
		}, {
			[]string{"--with-manifest"},
			[]string{prefix + ".osbuild-manifest.json"},
			"",
		}, {
			[]string{"--with-buildlog"},
			[]string{prefix + ".buildlog"},
			"",
		}, {
			[]string{"--with-sbom"},
			[]string{prefix + ".buildroot-build.spdx.json",
				prefix + ".image-os.spdx.json",
			},
			"",
		}, {
			[]string{"--with-manifest", "--with-sbom"},
			[]string{prefix + ".buildroot-build.spdx.json",
				prefix + ".image-os.spdx.json",
				prefix + ".osbuild-manifest.json",
			},
			"",
		},
		{
			[]string{"--format", "json", "--with-buildlog", "--progress", "file"},
			[]string{prefix + ".buildlog", prefix + ".progress"},
			"{\"success\": true}\n",
		},
		{
			[]string{"--format", "json", "--with-buildlog", "--progress", "debug"},
			[]string{prefix + ".buildlog"},
			"{\"success\": true}\n",
		},
		{
			[]string{"--with-upload-result"},
			[]string{prefix + ".upload-result"},
			"",
		},
	} {
		t.Run(strings.Join(tc.args, ","), func(t *testing.T) {
			outputDir := filepath.Join(t.TempDir(), "output")

			cmd := []string{
				"build",
				"qcow2",
				"--distro", "centos-9",
				"--cache", cacheDir,
				"--output-dir", outputDir,
			}
			cmd = append(cmd, tc.args...)
			restore = main.MockOsArgs(cmd)
			defer restore()

			script := makeFakeOsbuildScript()
			fakeOsbuildCmd := testutil.MockCommand(t, "osbuild", script)

			err := main.Run()
			require.NoError(t, err)

			// ensure output dir override works
			osbuildCall := fakeOsbuildCmd.CallArgsList()[0]
			outputDirPos := slices.Index(osbuildCall, "--output-directory")
			assert.True(t, outputDirPos > -1)
			assert.Equal(t, outputDir, osbuildCall[outputDirPos+1])

			if tc.expectedLog != "" {
				data, err := os.ReadFile(filepath.Join(outputDir, prefix+".buildlog"))
				assert.NoError(t, err)
				assert.Equal(t, tc.expectedLog, string(data))
			}

			// ensure we get exactly the expected files
			files, err := filepath.Glob(outputDir + "/*")
			assert.NoError(t, err)
			// we always have the qcow2 dir
			expectedFiles := append(tc.expectedFiles, "qcow")
			assert.Equal(t, len(expectedFiles), len(files), files)
			for _, expected := range tc.expectedFiles {
				_, err = os.Stat(filepath.Join(outputDir, expected))
				assert.NoError(t, err, fmt.Sprintf("file %q missing", expected))
			}
		})
	}
}

var failingOsbuild = `
cat - > "$0".stdin
echo "error on stdout"
>&2 echo "error on stderr"

sleep 0.1
>&3 echo '{"message": "osbuild-stage-output"}'
exit 1
`

func TestBuildIntegrationErrorsProgressVerbose(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	outputDir := t.TempDir()
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		"--distro", "centos-9",
		"--progress=verbose",
		"--output-dir", outputDir,
	})
	defer restore()

	testutil.MockCommand(t, "osbuild", failingOsbuild)

	var err error
	stdout, stderr := testutil.CaptureStdio(t, func() {
		err = main.Run()
	})
	assert.EqualError(t, err, "error running osbuild: exit status 1")

	assert.Contains(t, stdout, "error on stdout\n")
	assert.Contains(t, stderr, "error on stderr\n")
}

func TestBuildIntegrationErrorsProgressVerboseWithBuildlog(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	outputDir := t.TempDir()
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		"--distro", "centos-9",
		"--progress=verbose",
		"--with-buildlog",
		"--output-dir", outputDir,
	})
	defer restore()

	failingOsbuild := `#!/bin/sh
cat - > "$0".stdin
echo "error on stdout"
>&2 echo "error on stderr"
exit 1
`
	testutil.MockCommand(t, "osbuild", failingOsbuild)

	var err error
	stdout, _ := testutil.CaptureStdio(t, func() {
		err = main.Run()
	})
	assert.EqualError(t, err, "error running osbuild: exit status 1")

	// when the buildlog is used we do not get the direct output of
	// osbuild on stderr, to avoid races everything goes via stdout
	assert.Contains(t, stdout, "error on stdout\n")
	assert.Contains(t, stdout, "error on stderr\n")

	buildLog, err := os.ReadFile(filepath.Join(outputDir, fmt.Sprintf("centos-9-qcow2-%s.buildlog", arch.Current())))
	assert.NoError(t, err)
	assert.Equal(t, string(buildLog), `error on stdout
error on stderr
`)
}

func TestBuildIntegrationErrorsProgressTerm(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, withBuildlog := range []bool{false, true} {
		t.Run(fmt.Sprintf("with buildlog %v", withBuildlog), func(t *testing.T) {
			outputDir := t.TempDir()
			cmd := []string{
				"build",
				"qcow2",
				"--distro", "centos-9",
				"--progress=term",
				"--output-dir", outputDir,
			}
			if withBuildlog {
				cmd = append(cmd, "--with-buildlog")
			}
			restore = main.MockOsArgs(cmd)
			defer restore()

			testutil.MockCommand(t, "osbuild", failingOsbuild)

			var err error
			stdout, stderr := testutil.CaptureStdio(t, func() {
				err = main.Run()
			})
			assert.EqualError(t, err, `error running osbuild: exit status 1
BuildLog:
osbuild-stage-output
Output:
error on stdout
error on stderr
`)
			assert.NotContains(t, stdout, "error on stdout")
			assert.NotContains(t, stderr, "error on stderr")

			buildlogName := fmt.Sprintf("centos-9-qcow2-%s.buildlog", arch.Current())
			if withBuildlog {
				buildLog, err := os.ReadFile(filepath.Join(outputDir, buildlogName))
				assert.NoError(t, err)
				assert.Equal(t, string(buildLog), `error on stdout
error on stderr
osbuild-stage-output
`)
			} else {
				_, err := os.Stat(filepath.Join(outputDir, buildlogName))
				assert.True(t, os.IsNotExist(err))
			}
		})
	}
}

func TestManifestIntegrationWithSBOMWithOutputDir(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	outputDir := filepath.Join(t.TempDir(), "output-dir")

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{
		"manifest",
		"qcow2",
		"--arch=x86_64",
		"--distro=centos-9",
		fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
		"--with-sbom",
		"--output-dir", outputDir,
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)

	sboms, err := filepath.Glob(filepath.Join(outputDir, "*.spdx.json"))
	assert.NoError(t, err)
	assert.Equal(t, len(sboms), 2)
	assert.Equal(t, filepath.Join(outputDir, "centos-9-qcow2-x86_64.buildroot-build.spdx.json"), sboms[0])
	assert.Equal(t, filepath.Join(outputDir, "centos-9-qcow2-x86_64.image-os.spdx.json"), sboms[1])
}

func TestDescribeImageSmoke(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{
		"describe",
		"qcow2",
		"--distro=centos-9",
		"--arch=x86_64",
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)

	assert.Contains(t, fakeStdout.String(), `distro: centos-9
type: qcow2
arch: x86_64`)
}

func TestDescribeImageMinimal(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockDistroGetHostDistroName(func() (string, error) {
		return "centos-9", nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{
		"describe",
		"qcow2",
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	assert.NoError(t, err)

	assert.Contains(t, fakeStdout.String(), fmt.Sprintf(`distro: centos-9
type: qcow2
arch: %s`, arch.Current().String()))
}

func TestProgressFromCmd(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("progress", "auto", "")
	cmd.Flags().Bool("verbose", false, "")

	for _, tc := range []struct {
		progress string
		verbose  bool
		// XXX: progress should just export the types, then
		// this would be a bit nicer
		expectedProgress string
	}{
		// we cannto test the "auto/false" case because it
		// depends on if there is a terminal attached or not
		//{"auto", false, "*progress.terminalProgressBar"},
		{"auto", true, "*progress.verboseProgressBar"},
		{"term", false, "*progress.terminalProgressBar"},
		{"term", true, "*progress.terminalProgressBar"},
	} {
		assert.NoError(t, cmd.Flags().Set("progress", tc.progress))
		assert.NoError(t, cmd.Flags().Set("verbose", fmt.Sprintf("%v", tc.verbose)))
		pbar, err := main.ProgressFromCmd(cmd, progress.ProgressConfig{})
		assert.NoError(t, err)
		assert.Equal(t, tc.expectedProgress, fmt.Sprintf("%T", pbar))
	}
}

func TestManifestExtraRepos(t *testing.T) {
	if testing.Short() {
		t.Skip("manifest generation takes a while")
	}
	if !hasDepsolveDnf() {
		t.Skip("no osbuild-depsolve-dnf binary found")
	}

	if _, err := exec.LookPath("createrepo_c"); err != nil {
		t.Skip("need createrepo_c to run this test")
	}

	localRepoDir := filepath.Join(t.TempDir(), "repo")
	err := os.MkdirAll(localRepoDir, 0755)
	assert.NoError(t, err)
	err = exec.CommandContext(t.Context(), "cp", "-a", "../../test/data/rpm/dummy-1.0.0-0.noarch.rpm", localRepoDir).Run()
	assert.NoError(t, err)
	err = exec.CommandContext(t.Context(), "createrepo_c", localRepoDir).Run()
	assert.NoError(t, err)

	pkgHelloBlueprint := `
        [[packages]]
        name = "dummy"
`
	nativeArch := arch.Current()
	// setup test for cross-arch, if we happen to run on the
	// cross arch already just pick a different arch
	crossArch := arch.ARCH_AARCH64
	if arch.Current() == arch.ARCH_AARCH64 {
		crossArch = arch.ARCH_X86_64
	}

	for _, arch := range []arch.Arch{nativeArch, crossArch} {
		t.Run(arch.String(), func(t *testing.T) {
			restore := main.MockOsArgs([]string{
				"manifest",
				"qcow2",
				"--distro=centos-9",
				fmt.Sprintf("--arch=%s", arch),
				fmt.Sprintf("--extra-repo=file://%s", localRepoDir),
				"--blueprint", makeTestBlueprint(t, pkgHelloBlueprint),
			})
			defer restore()

			var fakeStdout bytes.Buffer
			restore = main.MockOsStdout(&fakeStdout)
			defer restore()

			err = main.Run()
			require.NoError(t, err)

			// our local repo got added
			assertJsonContains(t, fakeStdout.String(), `"path":"dummy-1.0.0-0.noarch.rpm"`)
			assertJsonContains(t, fakeStdout.String(), fmt.Sprintf(`"url":"file://%s"`, localRepoDir))
		})
	}
}

func TestManifestOverrideRepo(t *testing.T) {
	if testing.Short() {
		t.Skip("manifest generation takes a while")
	}
	if !hasDepsolveDnf() {
		t.Skip("no osbuild-depsolve-dnf binary found")
	}

	var fakeStderr bytes.Buffer
	restore := main.MockOsStderr(&fakeStderr)
	defer restore()

	restore = main.MockOsArgs([]string{
		"manifest",
		"qcow2",
		"--distro=centos-9",
		"--arch=x86_64",
		"--force-repo=http://xxx.abcdefgh-no-such-host.com/repo",
	})
	defer restore()

	// XXX: depsolvednf is very chatty and puts a bunch of output on stderr
	// we should probably silence this in images as its the job of the
	// error to catpure this. Use CaptureStdio here to ensure we don't
	// get noisy and confusing errors when this test runs.
	var err error
	testutil.CaptureStdio(t, func() {
		err = main.Run()
	})

	// When using dnf5, the error message differs substantially. More complete
	// error messages are already covered by the depsolvednf tests for both dnf
	// and dnf5. Here we just make sure the repo URL appears in the error
	// message with one of two fragments for each backend.
	assert.ErrorContains(t, err, "xxx.abcdefgh-no-such-host.com/repo")
	if !strings.Contains(err.Error(), "Cannot download repomd.xml") && !strings.Contains(err.Error(), "Usable URL not found") {
		assert.Failf(t, "Unexpected error message", "Error %q does not contain either of the expected messages for dnf or dnf5", err)
	}
	// XXX: we should probably look into "images" here, there is a bunch
	// of redundancy in the full error message:
	//
	// `error depsolving: running osbuild-depsolve-dnf failed:
	// DNF error occurred: RepoError: There was a problem reading a repository: Failed to download metadata for repo '9828718901ab404ac1b600157aec1a8b19f4b2139e7756f347fb0ecc06c92929' [forced repo#0 xxx.abcdefgh-no-such-host.com/repo: http://xxx.abcdefgh-no-such-host.com/repo]: Cannot download repomd.xml: Cannot download repodata/repomd.xml: All mirrors were tried`
}

func TestBuildCrossArchSmoke(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	crossArch := arch.ARCH_AARCH64
	if arch.Current() == arch.ARCH_AARCH64 {
		crossArch = arch.ARCH_X86_64
	}

	tmpdir := t.TempDir()
	for _, withCrossArch := range []bool{false, true} {
		cmd := []string{
			"build",
			"qcow2",
			"--distro", "centos-9",
			"--cache", tmpdir,
			"--output-dir", tmpdir,
		}
		if withCrossArch {
			cmd = append(cmd, fmt.Sprintf("--arch=%s", crossArch))
		}
		restore = main.MockOsArgs(cmd)
		defer restore()

		script := makeFakeOsbuildScript()
		fakeOsbuildCmd := testutil.MockCommand(t, "osbuild", script)

		var err error
		_, stderr := testutil.CaptureStdio(t, func() {
			err = main.Run()
		})
		assert.NoError(t, err)

		manifest, err := os.ReadFile(fakeOsbuildCmd.Path() + ".stdin")
		assert.NoError(t, err)
		pipelines, err := manifesttest.PipelineNamesFrom(manifest)
		assert.NoError(t, err)
		crossArchPipeline := "bootstrap-buildroot"
		crossArchWarning := fmt.Sprintf(`WARNING: using experimental cross-architecture building to build %q`, crossArch)
		if withCrossArch {
			assert.Contains(t, pipelines, crossArchPipeline)
			assert.Contains(t, stderr, crossArchWarning)
		} else {
			assert.NotContains(t, pipelines, crossArchPipeline)
			assert.NotContains(t, stderr, crossArchWarning)
		}
	}
}

func TestBuildIntegrationOutputFilename(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	tmpdir := t.TempDir()
	outputDir := filepath.Join(tmpdir, "output")
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
		"--distro", "centos-9",
		"--cache", tmpdir,
		"--output-dir", outputDir,
		// XXX: also test --output-name="foo.n.0" here which should
		// have exactly the same result (once the depsolving is mocked)
		"--output-name=foo.n.0.qcow2",
		"--with-manifest",
		"--with-sbom",
		"--with-buildlog",
	})
	defer restore()

	script := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", script)

	err := main.Run()
	assert.NoError(t, err)

	expectedFiles := []string{
		"foo.n.0.buildroot-build.spdx.json",
		"foo.n.0.image-os.spdx.json",
		"foo.n.0.osbuild-manifest.json",
		"foo.n.0.buildlog",
		"foo.n.0.qcow2",
	}
	files, err := filepath.Glob(outputDir + "/*")
	assert.NoError(t, err)
	assert.Equal(t, len(expectedFiles), len(files), files)
	for _, expected := range expectedFiles {
		_, err = os.Stat(filepath.Join(outputDir, expected))
		assert.NoError(t, err, fmt.Sprintf("file %q missing from %v", expected, files))
	}
}

func TestBuildIntegrationOutputNameTemplating(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	tmpdir := t.TempDir()
	outputDir := filepath.Join(tmpdir, "output")
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		"--distro", "centos-9",
		"--cache", tmpdir,
		"--output-dir", outputDir,
		"--output-name={{.Distribution.Name}}-{{.Distribution.MajorVersion}}-{{.Architecture}}",
		"--with-manifest",
		"--with-buildlog",
	})
	defer restore()

	currentArch := arch.Current().String()
	script := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", script)

	err := main.Run()
	require.NoError(t, err)

	prefix := fmt.Sprintf("centos-9-%s", currentArch)
	expectedFiles := []string{
		prefix + ".osbuild-manifest.json",
		prefix + ".buildlog",
		prefix + ".qcow2",
	}
	files, err := filepath.Glob(outputDir + "/*")
	assert.NoError(t, err)
	assert.Equal(t, len(expectedFiles), len(files), files)
	for _, expected := range expectedFiles {
		_, err = os.Stat(filepath.Join(outputDir, expected))
		assert.NoError(t, err, fmt.Sprintf("file %q missing from %v", expected, files))
	}
}

func TestBuildIntegrationOutputDirTemplating(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	currentArch := arch.Current().String()
	tmpdir := t.TempDir()

	for i, tc := range []struct {
		outputDir   string
		expectedDir string
	}{
		{
			"{{.Distribution.Identifier}}/{{.Image.Type}}",
			"centos-9/qcow2",
		},
		{
			"{{.Distribution.Identifier}}-{{.Architecture}}",
			"centos-9-" + currentArch,
		},
		{
			"plain-dir",
			"plain-dir",
		},
	} {
		t.Run(fmt.Sprintf("case-%d", i), func(t *testing.T) {
			base := filepath.Join(tmpdir, fmt.Sprintf("case-%d", i))
			outputDirTmpl := filepath.Join(base, tc.outputDir)
			expectedDir := filepath.Join(base, tc.expectedDir)

			restore := main.MockOsArgs([]string{
				"build",
				"qcow2",
				"--distro", "centos-9",
				"--cache", tmpdir,
				"--output-dir", outputDirTmpl,
			})
			defer restore()

			script := makeFakeOsbuildScript()
			testutil.MockCommand(t, "osbuild", script)

			err := main.Run()
			require.NoError(t, err)

			prefix := fmt.Sprintf("centos-9-qcow2-%s", currentArch)
			_, err = os.Stat(filepath.Join(expectedDir, prefix+".qcow2"))
			assert.NoError(t, err, "expected output file in expanded directory for template %q", tc.outputDir)
		})
	}
}

func TestDefaultOutputTmplBackwardCompat(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	res, err := main.GetOneImage("centos-9", "qcow2", "x86_64", nil)
	require.NoError(t, err)

	data := main.OutputTmplDataFor(res)
	got, err := main.ExpandOutputTmpl(main.DefaultOutputTmpl, data)
	require.NoError(t, err)
	assert.Equal(t, "centos-9-qcow2-x86_64", got,
		"default output template must produce {distro}-{imgtype}-{arch} when no extras are set")
}

func TestBuildIntegrationSingleOutput(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	tmpdir := t.TempDir()
	outputDir := filepath.Join(tmpdir, "output")
	restore = main.MockOsArgs([]string{
		"build",
		"qcow2",
		"--distro", "centos-9",
		"--cache", tmpdir,
		"--output-dir", outputDir,
	})
	defer restore()

	script := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", script)

	err := main.Run()
	require.NoError(t, err)

	successCount := strings.Count(fakeStdout.String(), "Image build successful:")
	assert.Equal(t, 1, successCount,
		"without extras, build must produce exactly one output, got stdout: %s", fakeStdout.String())

	currentArch := arch.Current().String()
	expectedImage := fmt.Sprintf("centos-9-qcow2-%s.qcow2", currentArch)
	_, err = os.Stat(filepath.Join(outputDir, expectedImage))
	assert.NoError(t, err, "expected image file %q in output dir", expectedImage)
}

func TestOutputFilenameStable(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, tc := range []struct {
		distro       string
		imgType      string
		expectedFile string
	}{
		{"centos-9", "qcow2", "centos-9-qcow2-x86_64.qcow2"},
		{"centos-9", "minimal-raw", "centos-9-minimal-raw-x86_64.raw.xz"},
		{"fedora-44", "minimal-raw-xz", "fedora-44-minimal-raw-xz-x86_64.raw.xz"},
		{"fedora-44", "minimal-raw-zst", "fedora-44-minimal-raw-zst-x86_64.raw.zst"},
		{"centos-9", "vmdk", "centos-9-vmdk-x86_64.vmdk"},
		{"centos-9", "vhd", "centos-9-vhd-x86_64.vhd"},
	} {
		t.Run(fmt.Sprintf("%s/%s", tc.distro, tc.imgType), func(t *testing.T) {
			res, err := main.GetOneImage(tc.distro, tc.imgType, "x86_64", nil)
			require.NoError(t, err)

			basename, err := main.BasenameFor(res, "")
			require.NoError(t, err)

			filename := res.ImgType.Filename()
			parts := strings.SplitN(filename, ".", 2)
			require.True(t, len(parts) > 1, "filename %q has no extension", filename)

			got := basename + "." + parts[1]
			assert.Equal(t, tc.expectedFile, got)
		})
	}
}

func TestBasenameFor(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	for _, tc := range []struct {
		imgTypeName string
		basename    string
		expected    string
	}{
		// no user provided output name
		{"qcow2", "", "centos-9-qcow2-x86_64"},
		{"minimal-raw", "", "centos-9-minimal-raw-x86_64"},
		// simple
		{"qcow2", "foo", "foo"},
		{"qcow2", "foo.n.0", "foo.n.0"},
		// with extension
		{"qcow2", "foo.n.0.qcow2", "foo.n.0"},
		{"minimal-raw", "foo.n.0.raw.xz", "foo.n.0"},
		// with the "wrong" extension, we just ignore that and trust
		// the user (what else could we do?)
		{"qcow2", "foo.n.0.raw", "foo.n.0.raw"},
		// templates
		{"qcow2", "{{.Distribution.Identifier}}-{{.Image.Type}}-{{.Architecture}}", "centos-9-qcow2-x86_64"},
		{"qcow2", "{{.Distribution.Name}}-{{.Distribution.MajorVersion}}", "centos-9"},
		// template with extension stripping
		{"qcow2", "{{.Distribution.Identifier}}.qcow2", "centos-9"},
	} {
		res, err := main.GetOneImage("centos-9", tc.imgTypeName, "x86_64", nil)
		require.NoError(t, err)
		got, err := main.BasenameFor(res, tc.basename)
		require.NoError(t, err)
		assert.Equal(t, tc.expected, got)
	}
}

func TestExpandOutputTmpl(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	res, err := main.GetOneImage("centos-9", "qcow2", "x86_64", nil)
	require.NoError(t, err)

	data := main.OutputTmplDataFor(res)
	assert.Equal(t, "centos-9", data.Distribution.Identifier)
	assert.Equal(t, "qcow2", data.Image.Type)
	assert.Equal(t, "x86_64", data.Architecture)
	assert.Equal(t, "centos", data.Distribution.Name)
	assert.Equal(t, 9, data.Distribution.MajorVersion)

	for _, tc := range []struct {
		tmpl      string
		extraName string
		expected  string
	}{
		{"{{.Distribution.Identifier}}-{{.Image.Type}}-{{.Architecture}}", "", "centos-9-qcow2-x86_64"},
		{"{{.Distribution.Identifier}}-{{.Extra.Name}}-{{.Architecture}}", "nginx", "centos-9-nginx-x86_64"},
		{"{{.Distribution.Identifier}}-{{.Extra.Name}}-{{.Architecture}}", "sysext-nginx", "centos-9-sysext-nginx-x86_64"},
		{"plain-name", "", "plain-name"},
	} {
		data.Extra.Name = tc.extraName
		got, err := main.ExpandOutputTmpl(tc.tmpl, data)
		require.NoError(t, err, "template: %s", tc.tmpl)
		assert.Equal(t, tc.expected, got, "template: %s, extra: %s", tc.tmpl, tc.extraName)
	}

	_, err = main.ExpandOutputTmpl("{{.BadField}}", data)
	assert.Error(t, err)

	extraData := main.OutputTmplDataFor(res)
	extraData.Extra.Name = "nginx"
	got, err := main.ExpandOutputTmpl(main.DefaultOutputTmpl, extraData)
	require.NoError(t, err)
	assert.Equal(t, "centos-9-qcow2-nginx-x86_64", got)
}

// XXX: move into as manifestgen.FakeDepsolve
func fakeDepsolve(solver *depsolvednf.Solver, cacheDir string, depsolveWarningsOutput io.Writer, packageSets map[string][]rpmmd.PackageSet, d distro.Distro, arch string) (map[string]depsolvednf.DepsolveResult, error) {
	if depsolveWarningsOutput != nil {
		_, _ = depsolveWarningsOutput.Write([]byte(`fake depsolve output`))
	}
	depsolvedSets, err := manifestmock.Depsolve(packageSets, arch, nil, true)
	if err != nil {
		return nil, err
	}
	return depsolvedSets, nil
}

func fakeContainerResolver(containerSources map[string][]container.SourceSpec, archName string) (map[string][]container.Spec, error) {
	containerSpecs := make(map[string][]container.Spec, len(containerSources))
	for plName, sourceSpecs := range containerSources {
		var containers []container.Spec
		for _, spec := range sourceSpecs {
			containers = append(containers, container.Spec{
				Source:  fmt.Sprintf("resolved-cnt-%s", spec.Source),
				Digest:  "sha256:" + testutil.SHA256For("digest:"+spec.Source),
				ImageID: "sha256:" + testutil.SHA256For("id:"+spec.Source),
				Arch:    common.Must(arch.FromString(archName)),
			})
		}
		containerSpecs[plName] = containers
	}
	return containerSpecs, nil
}

func TestManifestIntegrationWithRegistrations(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	// XXX: only "proxy_123", "server_url_123" are actually observable
	// in the manifest(?)
	fakeRegContent := `{
  "redhat": {
    "subscription": {
      "activation_key": "ak_123",
      "organization": "org_123",
      "server_url": "server_url_123",
      "base_url": "base_url_123",
      "insights": true,
      "rhc": true,
      "proxy": "proxy_123"
    }
  }
}`
	fakeRegistrationsPath := filepath.Join(t.TempDir(), "registrations.json")
	err := os.WriteFile(fakeRegistrationsPath, []byte(fakeRegContent), 0600)
	assert.NoError(t, err)

	// XXX: fake the depsolving or we will need full support for
	// subscripbed hosts in the tests
	restore = main.MockOsArgs([]string{
		"manifest",
		"qcow2",
		"--arch=x86_64",
		"--distro=rhel-9.6",
		"--registrations", fakeRegistrationsPath,
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err = main.Run()
	assert.NoError(t, err)

	// XXX: manifesttest really needs to grow more helpers
	assertJsonContains(t, fakeStdout.String(), `{"type":"org.osbuild.insights-client.config","options":{"config":{"proxy":"proxy_123"}}}`)
	assertJsonContains(t, fakeStdout.String(), `"type":"org.osbuild.systemd.unit.create","options":{"filename":"osbuild-subscription-register.service"`)
	assertJsonContains(t, fakeStdout.String(), `server_url_123`)
}

func TestManifestIntegrationWarningsHandling(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	testBlueprint := `
customizations.FIPS = true
`
	fipsWarning := "The host building this image is not running in FIPS mode. The image will still be FIPS compliant. If you have custom steps that generate keys or perform cryptographic operations, those must be considered non-compliant.\n"
	for _, tc := range []struct {
		extraCmdline   []string
		expectedErr    string
		expectedStderr string
	}{
		{nil, fipsWarning, ""},
		{[]string{"--ignore-warnings"}, "", fipsWarning},
	} {
		t.Run(fmt.Sprintf("extra-cmdline: %v", tc.extraCmdline), func(t *testing.T) {
			restore = main.MockOsArgs(append([]string{
				"manifest",
				"qcow2",
				"--arch=x86_64",
				"--distro=centos-9",
				fmt.Sprintf("--blueprint=%s", makeTestBlueprint(t, testBlueprint)),
			}, tc.extraCmdline...))
			defer restore()

			var fakeStdout bytes.Buffer
			restore = main.MockOsStdout(&fakeStdout)
			defer restore()

			var err error
			_, stderr := testutil.CaptureStdio(t, func() {
				err = main.Run()
			})
			if tc.expectedErr != "" {
				assert.ErrorContains(t, err, tc.expectedErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Contains(t, stderr, tc.expectedStderr)
		})
	}
}

func TestListImagesForceDefsDir(t *testing.T) {
	defsDir := t.TempDir()
	repoDir := t.TempDir()

	distroYAML := `---
distros:
  - name: simonos-1
    distro_like: fedora
    os_version: "1"
    release_version: "1"
    module_platform_id: "platform:s1"
    default_fs_type: "ext4"
    defs_path: simonos
    runner:
      name: org.osbuild.fedora45
      build_packages:
        - "glibc"
        - "systemd"
        - "python3"
`
	imageTypesYAML := `---
image_types:
  "container":
    filename: "container.oci.tar"
    mime_type: "application/x-tar"
    image_func: "container"
    bootable: false
    exports: ["container"]
    platforms:
      - arch: "x86_64"
      - arch: "aarch64"
    package_sets:
      os:
        - include:
            - "bash"
    extras:
      sysexts:
        nginx:
          package_sets:
            - include:
                - "nginx"
`
	repoJSON := `{
  "x86_64": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}],
  "aarch64": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}]
}`
	err := os.MkdirAll(filepath.Join(defsDir, "simonos"), 0755)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(defsDir, "simonos.yaml"), []byte(distroYAML), 0600)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(defsDir, "simonos", "imagetypes.yaml"), []byte(imageTypesYAML), 0600)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(repoDir, "simonos-1.json"), []byte(repoJSON), 0600)
	require.NoError(t, err)

	restore := main.MockOsArgs([]string{
		"list",
		"--force-defs-dir", defsDir,
		"--force-repo-dir", repoDir,
	})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err = main.Run()
	require.NoError(t, err)

	assert.Contains(t, fakeStdout.String(), "simonos-1")
	for _, line := range strings.Split(strings.TrimSpace(fakeStdout.String()), "\n") {
		assert.Contains(t, line, "simonos-1", "expected only simonos-1 distros, got: %s", line)
	}
}

func TestAllImageTypesHaveSingleExport(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	allImages, err := main.GetAllImages(nil)
	require.NoError(t, err)
	require.NotEmpty(t, allImages)

	for _, img := range allImages {
		exports := img.ImgType.Exports()
		assert.Equalf(t, 1, len(exports),
			"%s/%s/%s has %d exports %v, expected 1",
			img.ImgType.Arch().Distro().Name(),
			img.ImgType.Name(),
			img.ImgType.Arch().Name(),
			len(exports), exports,
		)
	}
}

func TestResolveExtras(t *testing.T) {
	available := []string{"sysext:nginx", "sysext:podman", "partition:boot"}

	resolved, err := main.ResolveExtras([]string{"sysext:nginx"}, available)
	require.NoError(t, err)
	assert.Equal(t, []string{"sysext:nginx"}, resolved)

	resolved, err = main.ResolveExtras([]string{"sysext:*"}, available)
	require.NoError(t, err)
	assert.Equal(t, []string{"sysext:nginx", "sysext:podman"}, resolved)

	resolved, err = main.ResolveExtras([]string{"*"}, available)
	require.NoError(t, err)
	assert.Equal(t, []string{"sysext:nginx", "sysext:podman", "partition:boot"}, resolved)

	resolved, err = main.ResolveExtras([]string{"*:*"}, available)
	require.NoError(t, err)
	assert.Equal(t, []string{"sysext:nginx", "sysext:podman", "partition:boot"}, resolved)

	resolved, err = main.ResolveExtras([]string{"sysext:ng*"}, available)
	require.NoError(t, err)
	assert.Equal(t, []string{"sysext:nginx"}, resolved)

	resolved, err = main.ResolveExtras(nil, available)
	require.NoError(t, err)
	assert.Nil(t, resolved)

	_, err = main.ResolveExtras([]string{"sysext:nonexistent"}, available)
	assert.EqualError(t, err, `unknown extra "sysext:nonexistent"`)
}

func TestBuildSBOMWithExtra(t *testing.T) {
	t.Cleanup(main.MockManifestgenDepsolver(fakeDepsolve))
	t.Cleanup(main.MockManifestgenContainerResolver(fakeContainerResolver))
	defsDir, repoDir := writeTestDistro(t)
	basename := "testdistro-1-container-" + arch.Current().String()
	want := []string{
		basename + ".image-os.spdx.json",
		basename + ".buildroot-build.spdx.json",
	}
	for _, extra := range []bool{false, true} {
		t.Run(fmt.Sprintf("extra=%t", extra), func(t *testing.T) {
			outputDir := t.TempDir()
			t.Cleanup(main.MockOsStdout(io.Discard))
			args := []string{
				"build", "container", "--distro", "testdistro-1",
				"--force-defs-dir", defsDir, "--force-repo-dir", repoDir,
				"--cache", t.TempDir(), "--output-dir", outputDir, "--with-sbom",
			}
			if extra {
				args = append(args, "--with-extra", "sysext:nginx")
			}
			t.Cleanup(main.MockOsArgs(args))
			testutil.MockCommand(t, "osbuild", makeFakeOsbuildMultiExportScript())
			require.NoError(t, main.Run())
			var got []string
			for _, name := range dirRelative(t, outputDir) {
				if strings.HasSuffix(name, ".spdx.json") {
					got = append(got, name)
				}
			}
			assert.ElementsMatch(t, want, got)
		})
	}
}

func TestBuildWithExtraRejectsEarlyOnUnknown(t *testing.T) {
	restore := main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	restore = main.MockOsArgs([]string{
		"build",
		"container",
		"--distro", "fedora-44",
		"--with-extra", "sysext:nonexistent",
	})
	defer restore()

	err := main.Run()
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown extra "sysext:nonexistent"`)
}

func makeFakeOsbuildMultiExportScript() string {
	return `
cat - > "$0".stdin

output_dir=""
exports=()
while [[ $# -gt 0 ]]; do
  case $1 in
    --output-directory)
      output_dir="$2"
      shift 2
      ;;
    --export)
      exports+=("$2")
      shift 2
      ;;
    *)
      shift 1
  esac
done
for export in "${exports[@]}"; do
  mkdir -p "$output_dir/$export"
  case $export in
    qcow2)
      echo "fake" > "$output_dir/$export/disk.qcow2"
      ;;
    container)
      echo "fake" > "$output_dir/$export/container.oci.tar"
      ;;
    sysext-*-erofs)
      name="${export#sysext-}"
      name="${name%-erofs}"
      echo "fake" > "$output_dir/$export/sysext-${name}.erofs"
      ;;
    *)
      echo "fake" > "$output_dir/$export/${export}.img"
      ;;
  esac
done
`
}

func writeTestDistro(t *testing.T) (defsDir, repoDir string) {
	t.Helper()
	defsDir, repoDir = t.TempDir(), t.TempDir()
	distroYAML := `---
distros:
  - name: testdistro-1
    distro_like: fedora
    os_version: "1"
    release_version: "1"
    module_platform_id: "platform:t1"
    default_fs_type: "ext4"
    defs_path: testdistro
    runner:
      name: org.osbuild.fedora45
      build_packages:
        - "glibc"
        - "systemd"
        - "python3"
`
	imageTypesYAML := `---
image_types:
  "container":
    filename: "container.oci.tar"
    mime_type: "application/x-tar"
    image_func: "container"
    bootable: false
    exports: ["container"]
    platforms:
      - arch: "x86_64"
      - arch: "aarch64"
      - arch: "ppc64le"
      - arch: "s390x"
    package_sets:
      os:
        - include:
            - "bash"
    extras:
      sysexts:
        nginx:
          package_sets:
            - include:
                - "nginx"
`
	repoJSON := `{
  "x86_64": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}],
  "aarch64": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}],
  "ppc64le": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}],
  "s390x": [{"name": "BaseOS", "baseurl": "http://example.com/repo"}]
}`
	err := os.MkdirAll(filepath.Join(defsDir, "testdistro"), 0755)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(defsDir, "testdistro.yaml"), []byte(distroYAML), 0600)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(defsDir, "testdistro", "imagetypes.yaml"), []byte(imageTypesYAML), 0600)
	require.NoError(t, err)
	err = os.WriteFile(filepath.Join(repoDir, "testdistro-1.json"), []byte(repoJSON), 0600)
	require.NoError(t, err)
	return defsDir, repoDir
}

func TestBuildWithExtrasMultipleOutputs(t *testing.T) {
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	defsDir, repoDir := writeTestDistro(t)

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	tmpdir := t.TempDir()
	outputDir := filepath.Join(tmpdir, "output")
	restore = main.MockOsArgs([]string{
		"build",
		"container",
		"--distro", "testdistro-1",
		"--force-defs-dir", defsDir,
		"--force-repo-dir", repoDir,
		"--cache", tmpdir,
		"--output-dir", outputDir,
		"--with-extra", "sysext:nginx",
	})
	defer restore()

	script := makeFakeOsbuildMultiExportScript()
	testutil.MockCommand(t, "osbuild", script)

	err := main.Run()
	require.NoError(t, err)

	currentArch := arch.Current().String()
	successCount := strings.Count(fakeStdout.String(), "Image build successful:")
	assert.Equal(t, 2, successCount,
		"build with one extra should produce two outputs, got stdout: %s", fakeStdout.String())

	expectedMain := fmt.Sprintf("testdistro-1-container-%s.oci.tar", currentArch)
	_, err = os.Stat(filepath.Join(outputDir, expectedMain))
	assert.NoError(t, err, "expected main image file %q", expectedMain)

	expectedExtra := fmt.Sprintf("testdistro-1-container-nginx-%s.erofs", currentArch)
	_, err = os.Stat(filepath.Join(outputDir, expectedExtra))
	assert.NoError(t, err, "expected sysext file %q", expectedExtra)
}

func TestCacheDirForUidRoot(t *testing.T) {
	assert.Equal(t, "/var/cache/image-builder/store", main.CacheDirForUid(0))
}

func TestCacheDirForUidNonRootXDG(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/tmp/test-xdg-cache")
	assert.Equal(t, "/tmp/test-xdg-cache/image-builder/store", main.CacheDirForUid(1000))
}

func TestCacheDirForUidNonRootFallback(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "")
	home, err := os.UserHomeDir()
	require.NoError(t, err)
	expected := filepath.Join(home, ".cache", "image-builder", "store")
	assert.Equal(t, expected, main.CacheDirForUid(1000))
}
