package defs

import (
	"fmt"
	"testing"

	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/osbuild/blueprint/pkg/blueprint"
	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/customizations/firmware"
	"github.com/osbuild/image-builder/pkg/customizations/fsnode"
	"github.com/osbuild/image-builder/pkg/customizations/kernelmodules"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/image"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/rpmmd"
)

func TestDiskImageUKIPackageSetFromYAML(t *testing.T) {
	d := DistroFactory("fedora-42").(*distribution)
	a, err := d.GetArch("x86_64")
	require.NoError(t, err)
	im, err := a.GetImageType("ami")
	require.NoError(t, err)
	var def ImageTypeYAML
	err = yaml.Unmarshal([]byte(`uki_separate: true
uki_strategy: kernel-install
uki_copy_modules: true
package_sets:
  uki:
    - include: [ukify]
      conditions:
        arm:
          when:
            arch: aarch64
          append:
            include: [arm-only]
`), &def)
	require.NoError(t, err)
	def.Image = "disk"
	loaded, err := newImageTypeFrom(d, a.(*architecture), def)
	require.NoError(t, err)
	assert.True(t, loaded.ukiSeparate)
	assert.True(t, loaded.ukiCopyModules)
	assert.Equal(t, manifest.UKIStrategyKernelInstall, loaded.ukiStrategy)
	it := *im.(*imageType)
	it.ukiSeparate = loaded.ukiSeparate
	it.ukiStrategy = loaded.ukiStrategy
	it.packageSets["uki"] = loaded.packageSets["uki"]
	repos := []rpmmd.RepoConfig{{Name: "uki-repo", PackageSets: []string{"uki"}}}
	mf, _, err := it.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)
	chains, err := mf.GetPackageSetChains()
	require.NoError(t, err)
	require.Len(t, chains["uki"], 1)
	assert.Equal(t, []string{"ukify", "kernel"}, chains["uki"][0].Include)
	assert.NotContains(t, chains["os"][0].Include, "kernel")
	assert.Equal(t, repos, chains["uki"][0].Repositories)
	it.ukiStrategy = "unknown"
	invalidMF, _, err := it.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)
	_, err = invalidMF.GetPackageSetChains()
	require.ErrorContains(t, err, `unsupported UKI strategy "unknown"`)
	it.ukiStrategy = manifest.UKIStrategyKernelInstall

	bp := &blueprint.Blueprint{Customizations: &blueprint.Customizations{Kernel: &blueprint.KernelCustomization{Name: "kernel-debug", Version: "7.3"}}}
	mf, _, err = it.Manifest(bp, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)
	chains, err = mf.GetPackageSetChains()
	require.NoError(t, err)
	assert.Contains(t, chains["uki"][0].Include, "kernel-debug-7.3")
	assert.NotContains(t, chains["os"][0].Include, "kernel-debug-7.3")

	it.ukiSeparate = false
	mf, _, err = it.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)
	chains, err = mf.GetPackageSetChains()
	require.NoError(t, err)
	assert.NotContains(t, chains, "uki")

	it.ukiSeparate = true
	delete(it.packageSets, "uki")
	mf, _, err = it.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)
	chains, err = mf.GetPackageSetChains()
	require.NoError(t, err)
	assert.Equal(t, []string{"kernel"}, chains["uki"][0].Include)

	def.UKISeparate = false
	_, err = newImageTypeFrom(d, a.(*architecture), def)
	require.ErrorContains(t, err, "uki_copy_modules requires uki_separate")
}

func TestUKIStrategyValidation(t *testing.T) {
	d := DistroFactory("fedora-42").(*distribution)
	a, err := d.GetArch("x86_64")
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		yaml     string
		expected string
	}{
		{"default", "uki_separate: true", ""},
		{"explicit", "uki_separate: true\nuki_strategy: kernel-install", ""},
		{"unknown", "uki_separate: true\nuki_strategy: ukify", `unsupported UKI strategy "ukify"`},
		{"without separate UKI", "uki_strategy: kernel-install", "uki_strategy requires uki_separate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var def ImageTypeYAML
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &def))
			def.Image = "disk"
			_, err := newImageTypeFrom(d, a.(*architecture), def)
			if tc.expected == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.expected)
			}
		})
	}
}

func TestUKIInstallValidation(t *testing.T) {
	d := DistroFactory("fedora-42").(*distribution)
	a, err := d.GetArch("x86_64")
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		yaml string
		want string
		err  string
	}{
		{name: "omitted", yaml: "uki_separate: true"},
		{name: "empty", yaml: `uki_install: ""`},
		{name: "type2", yaml: "uki_separate: true\nuki_install: type2", want: "type2"},
		{name: "type1", yaml: "uki_separate: true\nuki_install: type1", err: `unsupported uki_install value "type1"`},
		{name: "unknown", yaml: "uki_separate: true\nuki_install: invalid", err: `unsupported uki_install value "invalid"`},
		{name: "without separate UKI", yaml: "uki_install: type2", err: "uki_install requires uki_separate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var def ImageTypeYAML
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &def))
			def.Image = "disk"
			it, err := newImageTypeFrom(d, a.(*architecture), def)
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, it.ukiInstall)
		})
	}
}

func TestExpandKernelOptions(t *testing.T) {
	id := distro.ID{ImageID: "example-image", ImageVersion: "42.1"}
	config := &distro.ImageConfig{KernelOptions: []string{
		"quiet",
		"mount.usr=dissect",
		"systemd.image_filter=usr={{.Distro.ImageID}}_{{.Distro.ImageVersion}}",
		"arch={{.Arch}}",
	}}
	for _, archName := range []string{"x86_64", "aarch64"} {
		result, err := expandKernelOptions(config, id, archName)
		require.NoError(t, err)
		assert.Equal(t, []string{"quiet", "mount.usr=dissect", "systemd.image_filter=usr=example-image_42.1", "arch=" + archName}, result.KernelOptions)
	}
	assert.Equal(t, "arch={{.Arch}}", config.KernelOptions[3])

	for _, tc := range []struct{ option, message string }{
		{"{{.Arch", "cannot parse template for kernel option"},
		{"{{.Distro.NoSuchField}}", "cannot execute template for kernel option"},
	} {
		_, err := expandKernelOptions(&distro.ImageConfig{KernelOptions: []string{tc.option}}, id, "x86_64")
		require.ErrorContains(t, err, tc.message)
	}
	result, err := expandKernelOptions(nil, id, "x86_64")
	require.NoError(t, err)
	assert.Nil(t, result)
}

func isoTestImageType() *imageType {
	return &imageType{
		arch: &architecture{
			distro: &distribution{},
		},
		bootISO:  true,
		isoLabel: "iso-label",
	}
}

func TestInstallerCustomizationsHonorKernelOptions(t *testing.T) {
	for _, tc := range []struct {
		imageConfig          *distro.ImageConfig
		kernelCustomizations *blueprint.KernelCustomization
		expected             []string
	}{
		{
			nil,
			nil,
			nil,
		},
		{
			nil,
			&blueprint.KernelCustomization{
				Append: "debug",
			},
			[]string{"debug"},
		},
		{
			&distro.ImageConfig{
				KernelOptions: []string{"default"},
			},
			nil,
			[]string{"default"},
		},
		{
			&distro.ImageConfig{
				KernelOptions: []string{"default"},
			},
			&blueprint.KernelCustomization{
				Append: "debug",
			},
			[]string{"default", "debug"},
		},
	} {
		it := isoTestImageType()
		if ic := tc.imageConfig; ic != nil {
			it.imageConfig = *ic
		}
		c := &blueprint.Customizations{Kernel: tc.kernelCustomizations}

		isc, err := installerCustomizations(it, c, distro.ImageOptions{})
		require.NoError(t, err)
		assert.Equal(t, tc.expected, isc.KernelOptionsAppend)
	}
}

func TestInstallerCustomizationsOverridePreview(t *testing.T) {
	for _, tc := range []struct {
		distroPreview bool
		imageOptions  distro.ImageOptions
		expected      bool
	}{
		{
			true,
			distro.ImageOptions{},
			true,
		},
		{
			false,
			distro.ImageOptions{},
			false,
		},
		{
			true,
			distro.ImageOptions{Preview: common.ToPtr(false)},
			false,
		},
		{
			false,
			distro.ImageOptions{Preview: common.ToPtr(true)},
			true,
		},
	} {
		it := isoTestImageType()
		distro := it.arch.distro.(*distribution)
		distro.Preview = tc.distroPreview

		isc, err := installerCustomizations(it, nil, tc.imageOptions)
		require.NoError(t, err)
		assert.Equal(t, tc.expected, isc.Preview)
	}

}

func TestInstallerCustomizationsPackages(t *testing.T) {
	it := isoTestImageType()
	c := &blueprint.Customizations{
		Installer: &blueprint.InstallerCustomization{
			Packages: []blueprint.Package{
				{Name: "driver-pkg"},
				{Name: "versioned-pkg", Version: "1.0"},
			},
		},
	}

	isc, err := installerCustomizations(it, c, distro.ImageOptions{})
	require.NoError(t, err)
	assert.Equal(t, []string{"driver-pkg", "versioned-pkg-1.0"}, isc.Packages)
}

func TestInstallerCustomizationsPackagesEmpty(t *testing.T) {
	it := isoTestImageType()
	c := &blueprint.Customizations{}

	isc, err := installerCustomizations(it, c, distro.ImageOptions{})
	require.NoError(t, err)
	assert.Nil(t, isc.Packages)
}

func TestISOCustomizationsReplacesArchInVolumeID(t *testing.T) {
	for _, tc := range []struct {
		volumeID      string
		arch          arch.Arch
		expectedLabel string
	}{
		{
			volumeID:      "MyISO-$arch",
			arch:          arch.ARCH_X86_64,
			expectedLabel: "MyISO-x86_64",
		},
		{
			volumeID:      "MyISO-$arch",
			arch:          arch.ARCH_AARCH64,
			expectedLabel: "MyISO-aarch64",
		},
		{
			volumeID:      "MyISO-no-template",
			arch:          arch.ARCH_X86_64,
			expectedLabel: "MyISO-no-template",
		},
	} {
		t.Run(fmt.Sprintf("%s/%s", tc.volumeID, tc.arch), func(t *testing.T) {
			it := isoTestImageType()
			c := &blueprint.Customizations{
				ISO: &blueprint.ISOCustomization{
					VolumeID: tc.volumeID,
				},
			}
			isc, err := isoCustomizations(it, c, tc.arch)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedLabel, isc.Label)
		})
	}

	t.Run("nil-customizations-preserves-default", func(t *testing.T) {
		it := isoTestImageType()
		isc, err := isoCustomizations(it, nil, arch.ARCH_X86_64)
		require.NoError(t, err)
		assert.Equal(t, "iso-label", isc.Label)
	})
}

func TestReplaceBasictemplate(t *testing.T) {
	for _, tc := range []struct {
		input    string
		arch     arch.Arch
		expected string
	}{
		{
			input:    "$arch",
			arch:     arch.ARCH_X86_64,
			expected: arch.ARCH_X86_64.String(),
		},
		{
			input:    "foo/$arch/bar",
			arch:     arch.ARCH_AARCH64,
			expected: fmt.Sprintf("foo/%s/bar", arch.ARCH_AARCH64.String()),
		},
		{
			input:    "foo",
			arch:     arch.ARCH_AARCH64,
			expected: "foo",
		},
	} {
		assert.Equal(t, replaceBasicTemplate(tc.input, tc.arch), tc.expected)
	}
}

func TestDefaultTargetOverride(t *testing.T) {
	for _, tc := range []struct {
		confDefaultTarget string
		bpDefaultTarget   string
		expected          string
	}{
		{
			confDefaultTarget: "multi-user.target",
			bpDefaultTarget:   "graphical.target",
			expected:          "graphical.target",
		},
		{
			confDefaultTarget: "multi-user.target",
			bpDefaultTarget:   "",
			expected:          "multi-user.target",
		},
	} {
		t.Run(fmt.Sprintf("imageConfig: %s, blueprint: %s", tc.confDefaultTarget, tc.bpDefaultTarget), func(t *testing.T) {
			it := isoTestImageType()
			it.imageConfig.DefaultTarget = &tc.confDefaultTarget

			bp := &blueprint.Blueprint{
				Customizations: &blueprint.Customizations{
					Services: &blueprint.ServicesCustomization{
						DefaultTarget: tc.bpDefaultTarget,
					},
				},
			}

			osc, err := osCustomizations(
				it,
				rpmmd.PackageSet{},
				distro.ImageOptions{},
				nil,
				bp,
			)
			require.NoError(t, err)
			assert.Equal(t, tc.expected, osc.DefaultTarget)
		})
	}
}

func TestInitramfsExternalContent(t *testing.T) {
	it := isoTestImageType()
	it.imageConfig.KernelModules = &kernelmodules.KernelModules{From: "os"}
	it.imageConfig.Firmware = &firmware.Firmware{From: "firmware-source"}
	img, err := initramfsImage(it, &blueprint.Blueprint{}, distro.ImageOptions{}, nil, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, it.imageConfig.KernelModules, img.(*image.Initramfs).Customizations.KernelModules)
	assert.Equal(t, it.imageConfig.Firmware, img.(*image.Initramfs).Customizations.Firmware)
}

func TestInitramfsServices(t *testing.T) {
	it := isoTestImageType()
	it.imageConfig.EnabledServices = []string{"systemd-sysext-sysroot.service", "systemd-confext-sysroot.service"}
	it.imageConfig.DisabledServices = []string{"systemd-homed.service"}
	it.imageConfig.MaskedServices = []string{"initrd-cleanup.service"}
	img, err := initramfsImage(it, &blueprint.Blueprint{}, distro.ImageOptions{}, nil, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, it.imageConfig.EnabledServices, img.(*image.Initramfs).Customizations.EnabledServices)
	assert.Equal(t, it.imageConfig.DisabledServices, img.(*image.Initramfs).Customizations.DisabledServices)
	assert.Equal(t, it.imageConfig.MaskedServices, img.(*image.Initramfs).Customizations.MaskedServices)
}

func TestInitramfsInstallLangs(t *testing.T) {
	for _, langs := range [][]string{nil, {"C.UTF-8"}, {"en", "nl"}} {
		t.Run(fmt.Sprintf("langs=%v", langs), func(t *testing.T) {
			it := isoTestImageType()
			it.imageConfig.InstallLangs = langs
			img, err := initramfsImage(it, &blueprint.Blueprint{}, distro.ImageOptions{}, nil, nil, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, langs, img.(*image.Initramfs).Customizations.BaseRPMOptions.InstallLangs)
		})
	}
}

func TestInitramfsPackageSelection(t *testing.T) {
	for _, kernel := range []*blueprint.KernelCustomization{
		nil,
		{Name: "kernel-custom", Version: "1.2.3"},
	} {
		t.Run(fmt.Sprintf("kernel=%v", kernel), func(t *testing.T) {
			bp := &blueprint.Blueprint{
				Packages:       []blueprint.Package{{Name: "blueprint-package"}},
				Modules:        []blueprint.Package{{Name: "blueprint-module"}},
				EnabledModules: []blueprint.EnabledModule{{Name: "nodejs", Stream: "22"}},
				Customizations: &blueprint.Customizations{Kernel: kernel},
			}
			packageSets := map[string]rpmmd.PackageSet{
				"initramfs": {Include: []string{"systemd"}},
			}
			img, err := initramfsImage(isoTestImageType(), bp, distro.ImageOptions{}, packageSets, nil, nil, nil)
			require.NoError(t, err)
			pkgSet := img.(*image.Initramfs).Customizations.PackageSet
			assert.Equal(t, []string{"systemd"}, pkgSet.Include)
			assert.Empty(t, pkgSet.EnabledModules)
		})
	}
}

func TestSymlinksCustomizations(t *testing.T) {
	it := isoTestImageType()
	it.imageConfig.Symlinks = []*fsnode.Symlink{{Path: "/etc/link", Target: "../target"}}
	osc, err := osCustomizations(it, rpmmd.PackageSet{}, distro.ImageOptions{}, nil, &blueprint.Blueprint{})
	require.NoError(t, err)
	assert.Equal(t, it.imageConfig.Symlinks, osc.Symlinks)

	initramfs, err := initramfsImage(it, &blueprint.Blueprint{}, distro.ImageOptions{}, nil, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, it.imageConfig.Symlinks, initramfs.(*image.Initramfs).Customizations.Symlinks)

	it.bootable = true
	it.ostree.Name = "test"
	deployment, err := ostreeDeploymentCustomizations(it, nil)
	require.NoError(t, err)
	assert.Equal(t, it.imageConfig.Symlinks, deployment.Symlinks)
}

func TestInstallerCustomizationsCopyDTBs(t *testing.T) {
	it := isoTestImageType()
	it.installerConfig = distro.InstallerConfig{
		CopyDTBsToISO: common.ToPtr(true),
		CopyDTBsToESP: common.ToPtr(true),
	}
	isc, err := installerCustomizations(it, nil, distro.ImageOptions{})
	require.NoError(t, err)
	assert.True(t, isc.CopyDTBsToISO)
	assert.True(t, isc.CopyDTBsToESP)
}

func TestISOCustomizationsESPSize(t *testing.T) {
	it := isoTestImageType()
	require.NoError(t, yaml.Unmarshal([]byte("esp_size: 64 MiB\n"), &it.isoConfig))
	isc, err := isoCustomizations(it, nil, arch.ARCH_X86_64)
	require.NoError(t, err)
	assert.Equal(t, datasizes.Size(64*datasizes.MiB), isc.ESPSize)

	// The size can be inherited or overridden by an image type.
	inherited := (&distro.ISOConfig{}).InheritFrom(&it.isoConfig)
	require.NotNil(t, inherited.ESPSize)
	assert.Equal(t, isc.ESPSize, *inherited.ESPSize)
	overridden := (&distro.ISOConfig{ESPSize: common.ToPtr(datasizes.Size(32 * datasizes.MiB))}).InheritFrom(&it.isoConfig)
	assert.Equal(t, datasizes.Size(32*datasizes.MiB), *overridden.ESPSize)
}
