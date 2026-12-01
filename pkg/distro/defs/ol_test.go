package defs_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/blueprint/pkg/blueprint"
	"github.com/osbuild/image-builder/data/distrodefs"
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/distro/defs"
	"github.com/osbuild/image-builder/pkg/manifestgen/manifestmock"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/osbuild/manifesttest"
	"github.com/osbuild/image-builder/pkg/platform"
	"github.com/osbuild/image-builder/pkg/rpmmd"
)

// TestOracleLinuxPlatformOverrideInheritance preserves other distros' inherited overrides.
func TestOracleLinuxPlatformOverrideInheritance(t *testing.T) {
	for _, major := range []string{"9", "10"} {
		t.Run("rhel-"+major, func(t *testing.T) {
			baseDir := t.TempDir()
			require.NoError(t, os.CopyFS(baseDir, distrodefs.Data))
			distroYAML := fmt.Sprintf(`
distros:
  - name: test-distro-%[1]s
    vendor: redhat
    default_fs_type: xfs
    defs_path: rhel-%[1]s
`, major)
			require.NoError(t, os.WriteFile(filepath.Join(baseDir, "test-distro.yaml"), []byte(distroYAML), 0644))
			path := filepath.Join(baseDir, "rhel-"+major, "imagetypes.yaml")
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			oracleCondition := `        "overriding supported platforms for oracle linux images":`
			testCondition := `        "test inherited synthetic distro platform":
          when:
            distro_name: "test-distro"
          override:
            - arch: "x86_64"
              image_format: "vmdk"
`
			require.Contains(t, string(content), oracleCondition)
			content = []byte(strings.Replace(string(content), oracleCondition, testCondition+oracleCondition, 1))
			require.NoError(t, os.WriteFile(path, content, 0644))
			loader := defs.NewLoader(os.DirFS(baseDir))
			for _, tc := range []struct {
				distroName string
				imageType  string
				format     platform.ImageFormat
				arches     []arch.Arch
			}{
				{distroName: "test-distro-" + major, imageType: "qcow2", format: platform.FORMAT_VMDK, arches: []arch.Arch{arch.ARCH_X86_64}},
				{distroName: "test-distro-" + major, imageType: "vhd", format: platform.FORMAT_VMDK, arches: []arch.Arch{arch.ARCH_X86_64}},
				{distroName: "test-distro-" + major, imageType: "azure", format: platform.FORMAT_VMDK, arches: []arch.Arch{arch.ARCH_X86_64}},
				{distroName: "ol-" + major, imageType: "qcow2", format: platform.FORMAT_QCOW2, arches: []arch.Arch{arch.ARCH_X86_64, arch.ARCH_AARCH64}},
				{distroName: "ol-" + major, imageType: "vhd", format: platform.FORMAT_VHD, arches: []arch.Arch{arch.ARCH_X86_64, arch.ARCH_AARCH64}},
				{distroName: "ol-" + major, imageType: "azure", format: platform.FORMAT_VHD, arches: []arch.Arch{arch.ARCH_X86_64, arch.ARCH_AARCH64}},
			} {
				t.Run(tc.distroName+"/"+tc.imageType, func(t *testing.T) {
					dist, err := loader.NewDistroYAML(tc.distroName)
					require.NoError(t, err)
					require.NotNil(t, dist)
					imageType, ok := dist.ImageTypes()[tc.imageType]
					require.True(t, ok)
					platforms, err := imageType.PlatformsFor(dist.ID)
					require.NoError(t, err)
					require.Len(t, platforms, len(tc.arches))
					for i, p := range platforms {
						assert.Equal(t, tc.arches[i], p.Arch)
						assert.Equal(t, tc.format, p.ImageFormat)
					}
				})
			}
		})
	}
}

// TestOracleLinuxVHDManifests checks VHD conversion and exports for vhd and azure.
func TestOracleLinuxVHDManifests(t *testing.T) {
	tests := []struct {
		imageType          string
		conversion         string
		wrongConversion    string
		export             string
		filename           string
		conversionFilename string
	}{
		{
			imageType:          "vhd",
			conversion:         "vpc",
			wrongConversion:    "qcow2",
			export:             "vpc",
			filename:           "disk.vhd",
			conversionFilename: "disk.vhd",
		},
		{
			imageType:          "azure",
			conversion:         "vpc",
			wrongConversion:    "qcow2",
			export:             "xz",
			filename:           "disk.vhd.xz",
			conversionFilename: "image.vhd",
		},
		{
			imageType:          "qcow2",
			conversion:         "qcow2",
			wrongConversion:    "vpc",
			export:             "qcow2",
			filename:           "disk.qcow2",
			conversionFilename: "disk.qcow2",
		},
	}
	for _, distroName := range []string{"ol-9", "ol-10"} {
		for _, archName := range []string{"x86_64", "aarch64"} {
			for _, tc := range tests {
				t.Run(fmt.Sprintf("%s/%s/%s", distroName, archName, tc.imageType), func(t *testing.T) {
					dist := defs.DistroFactory(distroName)
					require.NotNil(t, dist)
					arch, err := dist.GetArch(archName)
					require.NoError(t, err)
					imgType, err := arch.GetImageType(tc.imageType)
					require.NoError(t, err)
					assert.Equal(t, []string{tc.export}, imgType.Exports())
					assert.Equal(t, tc.filename, imgType.Filename())

					repos := []rpmmd.RepoConfig{{Id: "test", BaseURLs: []string{"https://example.com/repo"}}}
					mf, _, err := imgType.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, repos, nil)
					require.NoError(t, err)
					packageSets, err := mf.GetPackageSetChains()
					require.NoError(t, err)
					packages, err := manifestmock.Depsolve(packageSets, archName, nil, false)
					require.NoError(t, err)
					serialized, err := mf.Serialize(packages, nil, nil, nil, nil)
					require.NoError(t, err)
					mani, err := manifesttest.NewManifestFromBytes(serialized)
					require.NoError(t, err)

					for _, export := range imgType.Exports() {
						assert.Contains(t, mani.PipelineNames(), export, "declared export must exist")
					}
					assert.NotContains(t, mani.PipelineNames(), tc.wrongConversion)
					conversion := mani.Pipeline(tc.conversion)
					require.NotNil(t, conversion)
					qemu := conversion.Stage("org.osbuild.qemu")
					require.NotNil(t, qemu)
					var conversionOptions struct {
						Filename string `json:"filename"`
						Format   struct {
							Type string `json:"type"`
						} `json:"format"`
					}
					require.NoError(t, json.Unmarshal(qemu.Options, &conversionOptions))
					assert.Equal(t, tc.conversion, conversionOptions.Format.Type)
					assert.Equal(t, tc.conversionFilename, conversionOptions.Filename)

					if tc.imageType == "azure" {
						xz := mani.Pipeline("xz")
						require.NotNil(t, xz)
						compression := xz.Stage("org.osbuild.xz")
						require.NotNil(t, compression)
						var options osbuild.XzStageOptions
						require.NoError(t, json.Unmarshal(compression.Options, &options))
						assert.Equal(t, tc.filename, options.Filename)
						var inputs osbuild.XzStageInputs
						require.NoError(t, json.Unmarshal(compression.Inputs, &inputs))
						assert.Equal(t, osbuild.NewXzStageInputs(osbuild.NewFilesInputPipelineObjectRef(
							tc.conversion, conversionOptions.Filename, nil)), &inputs)
					}
				})
			}
		}
	}
}
