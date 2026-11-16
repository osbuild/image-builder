package image_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/disk"
	"github.com/osbuild/image-builder/pkg/image"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/platform"
	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/osbuild/image-builder/pkg/runner"
)

func TestDiskImageSysextStandalone(t *testing.T) {
	for _, tc := range []struct {
		name       string
		standalone bool
	}{
		{"reuse OS", false},
		{"standalone", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			standalone := tc.standalone
			img := image.NewDiskImage(&platform.Data{Arch: arch.ARCH_X86_64, ImageFormat: platform.FORMAT_RAW}, "disk.raw")
			img.DiskCustomizations = manifest.NewDiskCustomizations()
			img.PartitionTable = &disk.PartitionTable{
				Type: disk.PT_GPT, Size: 1024 * 1024 * 1024,
				Partitions: []disk.Partition{{
					Start: 1024 * 1024, Size: 1023 * 1024 * 1024,
					Payload: &disk.Filesystem{Type: "ext4", Mountpoint: "/", UUID: "11111111-1111-1111-1111-111111111111"},
				}},
			}
			img.OSCustomizations.BasePackages = []string{"kernel"}
			img.OSCustomizations.BaseRPMOptions = osbuild.RPMStageOptions{GPGKeysFromTree: []string{"/base-key"}}
			img.Sysexts = []image.SysextConfig{{
				Name: "test", Format: "erofs", Standalone: standalone,
				PackageSet: rpmmd.PackageSet{Include: []string{"extension"}, Repositories: []rpmmd.RepoConfig{{Name: "extra"}}},
			}}
			mf := manifest.New()
			repos := []rpmmd.RepoConfig{
				{Name: "global"},
				{Name: "targeted", PackageSets: []string{"sysext-test-tree"}},
				{Name: "OS only", PackageSets: []string{"os"}},
			}
			_, err := img.InstantiateManifest(&mf, repos, &runner.Fedora{}, nil)
			require.NoError(t, err)
			chains, err := mf.GetPackageSetChains()
			require.NoError(t, err)
			if standalone {
				require.Len(t, chains["sysext-test-tree"], 1)
				assert.Equal(t, []string{"extension"}, chains["sysext-test-tree"][0].Include)
			} else {
				require.Len(t, chains["sysext-test-tree"], len(chains["os"])+1)
				assert.Equal(t, chains["os"], chains["sysext-test-tree"][:len(chains["os"])])
				assert.Equal(t, []string{"extension"}, chains["sysext-test-tree"][len(chains["os"])].Include)
			}

			last := chains["sysext-test-tree"][len(chains["sysext-test-tree"])-1]
			assert.Contains(t, last.Repositories, rpmmd.RepoConfig{Name: "extra"})
			assert.Contains(t, last.Repositories, repos[1])
			assert.Contains(t, last.Repositories, repos[0])
			if standalone {
				assert.NotContains(t, last.Repositories, repos[2])
			}
			assert.Contains(t, chains["os"][0].Repositories, repos[0])

			depsolved := mockPackageSets()
			installed := depsolved["os"].Transactions[0][0]
			installed.Files = []string{"/base-key"}
			depsolved["os"] = depsolvednf.DepsolveResult{Transactions: depsolvednf.TransactionList{{installed}}}
			added := installed
			added.Name = "extension"
			added.Checksum.Value = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			added.Files = nil
			transactions := depsolvednf.TransactionList{{installed}, {added}}
			if standalone {
				transactions = depsolvednf.TransactionList{{installed, added}}
			}
			depsolved["sysext-test-tree"] = depsolvednf.DepsolveResult{Transactions: transactions}
			data, err := mf.Serialize(depsolved, nil, nil, nil, nil)
			require.NoError(t, err)
			pipeline := findPipelineFromOsbuildManifest(t, data, "sysext-test-tree")
			require.NotNil(t, pipeline)
			var want []*osbuild.Stage
			packages := rpmmd.PackageList{added}
			opts := &osbuild.RPMStageOptions{}
			if standalone {
				packages = rpmmd.PackageList{installed, added}
				opts.GPGKeysFromTree = []string{"/base-key"}
			} else {
				want = append(want, osbuild.NewCopyStageSimple(
					&osbuild.CopyStageOptions{Paths: []osbuild.CopyStagePath{{From: "input://tree/", To: "tree:///"}}},
					osbuild.NewPipelineTreeInputs("tree", "os"),
				))
			}
			want = append(want, osbuild.NewRPMStage(opts, osbuild.NewRpmStageSourceFilesInputs(packages)))
			wantJSON, err := json.Marshal(want)
			require.NoError(t, err)
			gotJSON, err := json.Marshal(pipeline["stages"])
			require.NoError(t, err)
			assert.JSONEq(t, string(wantJSON), string(gotJSON))
		})
	}
}

func TestDiskImageUKIPipeline(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		enabled                 bool
		kernelOptionsBootloader bool
	}{
		{name: "disabled"},
		{name: "enabled", enabled: true},
		{name: "packaged cmdline", enabled: true, kernelOptionsBootloader: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewDiskImage(&platform.Data{Arch: arch.ARCH_X86_64, ImageFormat: platform.FORMAT_RAW}, "disk.raw")
			img.OSCustomizations.KernelName = "kernel"
			img.OSCustomizations.KernelOptionsBootloader = tc.kernelOptionsBootloader
			img.OSCustomizations.KernelOptionsAppend = []string{"quiet", "console=ttyS0"}
			img.OSCustomizations.InstallWeakDeps = true
			img.DiskCustomizations = manifest.NewDiskCustomizations()
			img.DiskCustomizations.MountConfiguration = osbuild.MOUNT_CONFIGURATION_UNITS
			const rootUUID = "11111111-1111-1111-1111-111111111111"
			img.PartitionTable = &disk.PartitionTable{
				Type: disk.PT_GPT, Size: 1024 * 1024 * 1024,
				Partitions: []disk.Partition{{Start: 1024 * 1024, Size: 1023 * 1024 * 1024,
					Payload: &disk.Filesystem{Type: "ext4", Mountpoint: "/", UUID: rootUUID, FSTabOptions: "noatime"}}},
			}
			if tc.enabled {
				img.OSCustomizations.Hostonly = true
				img.UKI = &image.UKIConfig{
					PackageSet:  rpmmd.PackageSet{Include: []string{"ukify"}, Repositories: []rpmmd.RepoConfig{{Name: "extra"}}},
					CopyModules: true,
				}
			}
			repos := []rpmmd.RepoConfig{{Name: "global"}, {Name: "UKI only", PackageSets: []string{"uki"}}, {Name: "OS only", PackageSets: []string{"os"}}}
			mf := manifest.New()
			_, err := img.InstantiateManifest(&mf, repos, &runner.Fedora{}, nil)
			require.NoError(t, err)
			chains, err := mf.GetPackageSetChains()
			require.NoError(t, err)
			if !tc.enabled {
				assert.NotContains(t, chains, "uki")
				assert.Contains(t, chains["os"][0].Include, "kernel")
				return
			}
			require.Len(t, chains["uki"], 1)
			assert.Equal(t, []string{"ukify", "kernel"}, chains["uki"][0].Include)
			assert.Equal(t, []rpmmd.RepoConfig{{Name: "extra"}, repos[0], repos[1]}, chains["uki"][0].Repositories)
			assert.True(t, chains["uki"][0].InstallWeakDeps)
			assert.NotContains(t, chains["os"][0].Repositories, repos[1])
			assert.NotContains(t, chains["os"][0].Include, "kernel")

			depsolved := mockPackageSets()
			kernel := depsolved["os"].Transactions[0][0]
			kernel.Version, kernel.Release, kernel.Arch = "7.3", "1.fc42", "x86_64"
			pkg := kernel
			pkg.Name = "ukify"
			pkg.Checksum.Value = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			pkg.RemoteLocations = []string{"https://example.com/ukify"}
			depsolved["uki"] = depsolvednf.DepsolveResult{Transactions: depsolvednf.TransactionList{{pkg, kernel}}, Repos: depsolved["os"].Repos}
			depsolved["os"] = depsolved["build"]
			data, err := mf.Serialize(depsolved, nil, nil, nil, nil)
			require.NoError(t, err)
			pipeline := findPipelineFromOsbuildManifest(t, data, "uki")
			require.NotNil(t, pipeline)
			ukiRPM := findStageFromOsbuildPipeline(t, pipeline, "org.osbuild.rpm")
			require.NotNil(t, ukiRPM)
			assert.NotContains(t, ukiRPM["options"], "disable_dracut")
			osPipeline := findPipelineFromOsbuildManifest(t, data, "os")
			require.NotNil(t, osPipeline)
			osRPM := findStageFromOsbuildPipeline(t, osPipeline, "org.osbuild.rpm")
			require.NotNil(t, osRPM)
			assert.Equal(t, true, osRPM["options"].(map[string]interface{})["disable_dracut"])
			assert.Nil(t, findStageFromOsbuildPipeline(t, osPipeline, "org.osbuild.dracut"))
			assert.Contains(t, string(data), "https://example.com/ukify")
			assert.Contains(t, string(data), pkg.Checksum.Value)
			modulesStage := findStageFromOsbuildPipeline(t, osPipeline, "org.osbuild.kernel-modules.copy")
			require.NotNil(t, modulesStage)
			assert.Equal(t, map[string]interface{}{"kernel_version": kernel.EVRA()}, modulesStage["options"])
			stages, err := json.Marshal(pipeline["stages"])
			require.NoError(t, err)
			assert.Contains(t, string(stages), pkg.Checksum.Value)
			cmdlineStage := findStageFromOsbuildPipeline(t, pipeline, "org.osbuild.kernel-cmdline")
			if tc.kernelOptionsBootloader {
				assert.Nil(t, cmdlineStage)
				return
			}
			require.NotNil(t, cmdlineStage)
			assert.Equal(t, map[string]interface{}{
				"root_fs_uuid": rootUUID,
				"kernel_opts":  "rootflags=noatime quiet console=ttyS0",
			}, cmdlineStage["options"])
			cmdlineIndex := strings.Index(string(stages), `"type":"org.osbuild.kernel-cmdline"`)
			rpmIndex := strings.Index(string(stages), `"type":"org.osbuild.rpm"`)
			require.NotEqual(t, -1, cmdlineIndex)
			require.NotEqual(t, -1, rpmIndex)
			assert.Less(t, cmdlineIndex, rpmIndex)
			ukiIndex := strings.Index(string(data), `"name":"uki"`)
			osIndex := strings.Index(string(data), `"name":"os"`)
			require.NotEqual(t, -1, ukiIndex)
			require.NotEqual(t, -1, osIndex)
			assert.Less(t, ukiIndex, osIndex)
		})
	}
}

func TestDiskImageRejectsFIPSWithSeparateUKI(t *testing.T) {
	img := image.NewDiskImage(&platform.Data{Arch: arch.ARCH_X86_64, ImageFormat: platform.FORMAT_RAW}, "disk.raw")
	img.OSCustomizations.FIPS = true
	img.UKI = &image.UKIConfig{}

	mf := manifest.New()
	_, err := img.InstantiateManifest(&mf, nil, &runner.Fedora{}, nil)
	require.ErrorContains(t, err, "FIPS is not supported with a separate UKI")
}

func TestDiskImageUKIRequiresPackages(t *testing.T) {
	img := image.NewDiskImage(&platform.Data{Arch: arch.ARCH_X86_64, ImageFormat: platform.FORMAT_RAW}, "disk.raw")
	img.UKI = &image.UKIConfig{}
	mf := manifest.New()
	_, err := img.InstantiateManifest(&mf, nil, &runner.Fedora{}, nil)
	require.NoError(t, err)
	_, err = mf.GetPackageSetChains()
	require.ErrorContains(t, err, "UKI requires a kernel package")
}
