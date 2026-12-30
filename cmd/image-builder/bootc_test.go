package main_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	main "github.com/osbuild/image-builder/cmd/image-builder"
	"github.com/osbuild/image-builder/pkg/bib/osinfo"
	"github.com/osbuild/image-builder/pkg/bootc"
	"github.com/osbuild/image-builder/pkg/osbuild/manifesttest"
	testrepos "github.com/osbuild/image-builder/test/data/repositories"
)

func mockBootcInfo() *bootc.Info {
	return &bootc.Info{
		Imgref:  "quay.io/test/bootc:latest",
		ImageID: "sha256:abc123",
		Arch:    "x86_64",
	}
}

func TestBootcInspectDefaultYAML(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		assert.Equal(t, "quay.io/test/bootc:latest", ref)
		return mockBootcInfo(), nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect", "--ref=quay.io/test/bootc:latest"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	output := fakeStdout.String()
	assert.Contains(t, output, "imgref: quay.io/test/bootc:latest")
	assert.Contains(t, output, "imageid: sha256:abc123")
	assert.Contains(t, output, "arch: x86_64")
}

func TestBootcInspectExplicitYAML(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		return mockBootcInfo(), nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect", "--ref=quay.io/test/bootc:latest", "--format=yaml"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	output := fakeStdout.String()
	assert.Contains(t, output, "imgref: quay.io/test/bootc:latest")
}

func TestBootcInspectJSON(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		return mockBootcInfo(), nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect", "--ref=quay.io/test/bootc:latest", "--format=json"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	var parsed map[string]interface{}
	err = json.Unmarshal(fakeStdout.Bytes(), &parsed)
	require.NoError(t, err, "output must be valid JSON")
	assert.Equal(t, "quay.io/test/bootc:latest", parsed["Imgref"])
	assert.Equal(t, "sha256:abc123", parsed["ImageID"])
	assert.Equal(t, "x86_64", parsed["Arch"])
}

func TestBootcInspectUnsupportedFormat(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		return mockBootcInfo(), nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect", "--ref=quay.io/test/bootc:latest", "--format=xml"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.EqualError(t, err, `unsupported format "xml", supported formats: yaml, json`)
}

func TestBootcInspectResolveError(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		return nil, fmt.Errorf("cannot resolve %q", ref)
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect", "--ref=quay.io/bad/ref:latest"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.EqualError(t, err, `cannot resolve "quay.io/bad/ref:latest"`)
}

func TestBootcInspectMissingRef(t *testing.T) {
	restore := main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		return mockBootcInfo(), nil
	})
	defer restore()

	restore = main.MockOsArgs([]string{"bootc", "inspect"})
	defer restore()

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	err := main.Run()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ref")
}

func TestBootcManifestEmbeddedBlueprint(t *testing.T) {
	const embedded = `name = "Fedora CoreOS"
[customizations.ignition.firstboot]
empty = true
[customizations.kernel]
append = "$ignition_firstboot ignition.platform.id=qemu"
[customizations.bootloader.grub2]
terminal_input = ["serial", "console"]
`
	fsys := fstest.MapFS{
		"etc/os-release": {Data: []byte("NAME=Fedora\nID=fedora\nVERSION_ID=45\n")},
		"usr/lib/image-builder/bootc/variant.d/qemu/blueprint.toml": {Data: []byte(embedded)},
	}
	t.Cleanup(main.MockBootcResolveInfo(func(ref, variant string) (*bootc.Info, error) {
		assert.Equal(t, "qemu", variant)
		info := mockBootcInfo()
		info.DefaultRootFs = "xfs"
		info.Size = 1024 * 1024 * 1024
		var err error
		info.OSInfo, err = osinfo.Load(fsys, variant)
		if err != nil {
			return nil, err
		}
		return info, nil
	}))
	t.Cleanup(main.MockManifestgenContainerResolver(fakeContainerResolver))
	t.Cleanup(main.MockNewRepoRegistry(testrepos.New))

	for _, tc := range []struct {
		name    string
		path    string
		wantArg string
	}{
		{"embedded", "", "ignition.platform.id=qemu"},
		{"empty external", makeTestBlueprint(t, ""), ""},
		{"external", makeTestBlueprint(t, `[customizations.kernel]
append = "quiet"`), "quiet"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"manifest", "qcow2", "--arch=x86_64", "--bootc-ref=quay.io/test/bootc:latest", "--bootc-variant=qemu"}
			if tc.path != "" {
				args = append(args, "--blueprint="+tc.path)
			}
			t.Cleanup(main.MockOsArgs(args))
			var stdout bytes.Buffer
			t.Cleanup(main.MockOsStdout(&stdout))
			require.NoError(t, main.Run())
			mani, err := manifesttest.NewManifestFromBytes(stdout.Bytes())
			require.NoError(t, err)
			image := mani.Pipeline("image")
			require.NotNil(t, image)
			install := image.Stage("org.osbuild.bootc.install-to-filesystem")
			require.NotNil(t, install)
			if tc.wantArg != "" {
				assert.Contains(t, string(install.Options), tc.wantArg)
			}
			ignition := image.Stage("org.osbuild.ignition")
			if tc.path == "" {
				require.NotNil(t, ignition)
				assert.JSONEq(t, `{"target":"mount://boot/"}`, string(ignition.Options))
				assert.NotNil(t, image.Stage("org.osbuild.grub2.d"))
			} else {
				assert.NotContains(t, string(install.Options), "ignition.platform.id=qemu")
				assert.Nil(t, ignition)
				assert.Nil(t, image.Stage("org.osbuild.grub2.d"))
			}
		})
	}
}
