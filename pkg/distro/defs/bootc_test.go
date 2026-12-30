package defs

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"testing"

	"github.com/osbuild/blueprint/pkg/blueprint"
	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/internal/randutil"
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/bib/osinfo"
	"github.com/osbuild/image-builder/pkg/bootc"
	"github.com/osbuild/image-builder/pkg/container"
	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/disk"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/distro/bootc/bootctest"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/manifestgen/manifestmock"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/osbuild/manifesttest"
	"github.com/osbuild/image-builder/pkg/platform"
	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewBootc(t *testing.T) {
	type testCase struct {
		info           *bootc.Info
		expectedDistro *BootcDistro
		expectedError  string
	}

	testCases := map[string]testCase{
		"empty": {
			expectedError: "failed to initialize bootc distro: container info is empty",
		},

		"ok": {
			info: &bootc.Info{
				ContainerType: bootc.ContainerTypeAbootEFI,
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "arm64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "distroID",
						VersionID: "83",
					},
				},
			},
			expectedDistro: &BootcDistro{
				containerType: bootc.ContainerTypeAbootEFI,
				imgref:        "example.com/containers/distro-bootc:version12",
				imageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref:   "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "distroID",
						VersionID: "83",
					},
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "distroID",
						VersionID: "83",
					},
				},
				id: distro.ID{
					Name:         "bootc-distroID",
					MajorVersion: 83,
					MinorVersion: -1,
				},

				releasever:    "83",
				defaultFs:     "xfs",
				rootfsMinSize: 200 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"aarch64": &architecture{
						arch: arch.ARCH_AARCH64,
					},
				},
			},
		},

		"noimgref": {
			info: &bootc.Info{
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "aarch64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "fedora",
						VersionID: "2000",
					},
				},
			},
			expectedError: "failed to initialize bootc distro: missing required info: Imgref",
		},

		"noimageid": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				Arch:          "amd64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},

				releasever:    "5000",
				defaultFs:     "xfs",
				rootfsMinSize: 200 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"missing-multiple": {
			info: &bootc.Info{
				Imgref: "example.com/containers/distro-bootc:version12",
			},
			expectedError: "failed to initialize bootc distro: missing required info: Arch, DefaultRootFs, Size, OSInfo",
		},

		"defaultrootfs-from-partition-table": {
			// When DefaultRootFs is empty but disk.yaml provides a partition
			// table with root filesystem, use the fs type from the partition table
			info: &bootc.Info{
				Imgref:  "example.com/containers/distro-bootc:version12",
				ImageID: "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:    "x86_64",
				Size:    100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4",
									Mountpoint: "/",
								},
							},
						},
					},
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				imageID:     "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4",
									Mountpoint: "/",
								},
							},
						},
					},
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4",
									Mountpoint: "/",
								},
							},
						},
					},
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},
				releasever:    "5000",
				defaultFs:     "ext4",
				rootfsMinSize: 200 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"disk-yaml-overrides-bootc-config": {
			// When both bootc config (DefaultRootFs) and disk.yaml (PartitionTable)
			// provide root filesystem type, disk.yaml should always take priority
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs", // bootc config says xfs
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4", // disk.yaml says ext4
									Mountpoint: "/",
								},
							},
						},
					},
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				imageID:     "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4",
									Mountpoint: "/",
								},
							},
						},
					},
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Filesystem{
									Type:       "ext4",
									Mountpoint: "/",
								},
							},
						},
					},
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},
				releasever:    "5000",
				defaultFs:     "ext4", // disk.yaml wins over bootc config
				rootfsMinSize: 200 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"defaultrootfs-from-partition-table-btrfs": {
			// Test with btrfs subvolumes as root filesystem
			info: &bootc.Info{
				Imgref:  "example.com/containers/distro-bootc:version12",
				ImageID: "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:    "x86_64",
				Size:    100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Btrfs{
									Subvolumes: []disk.BtrfsSubvolume{
										{
											Name:       "root",
											Mountpoint: "/",
										},
									},
								},
							},
						},
					},
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				imageID:     "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Btrfs{
									Subvolumes: []disk.BtrfsSubvolume{
										{
											Name:       "root",
											Mountpoint: "/",
										},
									},
								},
							},
						},
					},
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					PartitionTable: &disk.PartitionTable{
						Type: disk.PT_GPT,
						Partitions: []disk.Partition{
							{
								Payload: &disk.Btrfs{
									Subvolumes: []disk.BtrfsSubvolume{
										{
											Name:       "root",
											Mountpoint: "/",
										},
									},
								},
							},
						},
					},
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},
				releasever:    "5000",
				defaultFs:     "btrfs",
				rootfsMinSize: 200 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"osinfo-without-values": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "aarch64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo:        &osinfo.Info{},
			},
			expectedError: "failed to initialize bootc distro: missing required info: OSInfo.OSRelease.ID, OSInfo.OSRelease.VersionID",
		},

		"rootfs-size-multiplier-fractional": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(1.5),
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				imageID:     "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(1.5),
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(1.5),
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},
				releasever:    "5000",
				defaultFs:     "xfs",
				rootfsMinSize: 150 * datasizes.MiB,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"rootfs-size-multiplier-zero": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(0.0),
				},
			},
			expectedDistro: &BootcDistro{
				imgref:      "example.com/containers/distro-bootc:version12",
				imageID:     "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				buildImgref: "example.com/containers/distro-bootc:version12",
				sourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(0.0),
				},
				buildSourceInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(0.0),
				},
				id: distro.ID{
					Name:         "bootc-aos",
					MajorVersion: 5000,
					MinorVersion: -1,
				},
				releasever:    "5000",
				defaultFs:     "xfs",
				rootfsMinSize: 0,
				arches: map[string]distro.Arch{
					"x86_64": &architecture{
						arch: arch.ARCH_X86_64,
					},
				},
			},
		},

		"rootfs-size-multiplier-negative": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(-1.0),
				},
			},
			expectedError: "failed to initialize bootc distro: rootfs_size_multiplier must be a non-negative, finite number, got -1",
		},

		"rootfs-size-multiplier-nan": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(math.NaN()),
				},
			},
			expectedError: "failed to initialize bootc distro: rootfs_size_multiplier must be a non-negative, finite number, got NaN",
		},

		"rootfs-size-multiplier-positive-infinity": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(math.Inf(1)),
				},
			},
			expectedError: "failed to initialize bootc distro: rootfs_size_multiplier must be a non-negative, finite number, got +Inf",
		},

		"rootfs-size-multiplier-overflow": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "x86_64",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
					RootfsSizeMultiplier: common.ToPtr(1e30),
				},
			},
			expectedError: "failed to initialize bootc distro: rootfs_size_multiplier 1e+30 is too large for container size 104857600",
		},

		"unknown-arch": {
			info: &bootc.Info{
				Imgref:        "example.com/containers/distro-bootc:version12",
				ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
				Arch:          "not-an-arch",
				DefaultRootFs: "xfs",
				Size:          100 * datasizes.MiB,
				OSInfo: &osinfo.Info{
					OSRelease: osinfo.OSRelease{
						ID:        "aos",
						VersionID: "5000",
					},
				},
			},
			expectedError: "failed to set bootc distro architecture: unsupported architecture \"not-an-arch\"",
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			require := require.New(t)

			d, err := NewBootc("bootc", tc.info)

			if tc.expectedError != "" {
				require.EqualError(err, tc.expectedError)
				return
			}

			require.NotNil(d)
			loadImageTypes(t, tc.expectedDistro)
			require.Equal(tc.expectedDistro, d)
		})
	}
}

func TestSetBuildContainer(t *testing.T) {
	// base bootc container info to initialise the distro before setting the
	// build container info
	baseBootcInfo := &bootc.Info{
		Imgref:        "example.com/containers/distro-bootc:version12",
		ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
		Arch:          "aarch64",
		DefaultRootFs: "xfs",
		Size:          100 * datasizes.MiB,
		OSInfo: &osinfo.Info{
			OSRelease: osinfo.OSRelease{
				ID:        "whatever",
				VersionID: "39",
			},
		},
	}

	type testCase struct {
		buildInfo       *bootc.Info
		expectedImgref  string
		expectedImageID string
		expectedError   string
	}

	testCases := map[string]testCase{
		"empty": {
			expectedError: "failed to set build container for bootc distro: container info is empty",
		},

		"ok": {
			buildInfo: &bootc.Info{
				Imgref:  "example.com/containers/distro-bootc:build42",
				ImageID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				Arch:    "arm64",
			},
			expectedImgref:  "example.com/containers/distro-bootc:build42",
			expectedImageID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},

		"noimgref": {
			buildInfo: &bootc.Info{
				ImageID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
				Arch:    "arm64",
			},
			expectedError: "failed to set build container for bootc distro: missing required info: Imgref",
		},

		"missing-multiple": {
			buildInfo: &bootc.Info{
				ImageID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
			},
			expectedError: "failed to set build container for bootc distro: missing required info: Imgref, Arch",
		},

		"noimageid": {
			buildInfo: &bootc.Info{
				Imgref: "example.com/containers/distro-bootc:build13",
				Arch:   "arm64",
			},
			expectedImgref: "example.com/containers/distro-bootc:build13",
		},

		"arch-mismatch": {
			buildInfo: &bootc.Info{
				Imgref: "example.com/containers/distro-bootc:build99",
				Arch:   "amd64",
			},
			expectedError: "failed to set build container for bootc distro: build container architecture \"x86_64\" does not match base container \"aarch64\"",
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			require := require.New(t)
			bd, err := NewBootc("bootc", baseBootcInfo)
			require.NoError(err)
			require.NotNil(bd)

			err = bd.SetBuildContainer(tc.buildInfo)
			if tc.expectedError != "" {
				require.EqualError(err, tc.expectedError)
				return
			}

			require.Equal(tc.expectedImgref, bd.buildImgref)
			require.Equal(tc.expectedImageID, bd.buildImageID)
		})
	}
}

func TestSetBuildContainerWrongNumArches(t *testing.T) {
	baseBootcInfo := &bootc.Info{
		Imgref:        "example.com/containers/distro-bootc:version12",
		ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
		Arch:          "aarch64",
		DefaultRootFs: "xfs",
		Size:          100 * datasizes.MiB,
		OSInfo: &osinfo.Info{
			OSRelease: osinfo.OSRelease{
				ID:        "whatever",
				VersionID: "39",
			},
		},
	}
	buildInfo := &bootc.Info{
		Imgref: "example.com/containers/distro-bootc:build99",
		Arch:   "aarch64",
	}

	require := require.New(t)
	bd, err := NewBootc("bootc", baseBootcInfo)
	require.NoError(err)
	require.NotNil(bd)

	require.Len(bd.arches, 1)

	// add a second architecture to test the error handling
	bd.arches["s390x"] = &architecture{
		distro:     bd,
		arch:       arch.ARCH_S390X,
		imageTypes: map[string]distro.ImageType{},
	}
	require.EqualError(bd.SetBuildContainer(buildInfo), "found 2 architectures for bootc distro while setting build container: bootc distro should have exactly 1 architecture")

	// remove the architectures to test the error handling
	bd.arches = nil
	require.EqualError(bd.SetBuildContainer(buildInfo), "found 0 architectures for bootc distro while setting build container: bootc distro should have exactly 1 architecture")
}

// Helper function for loading static bootc image type definitions onto the
// expected distro object.
func loadImageTypes(t *testing.T, d *BootcDistro) {
	t.Helper()

	require := require.New(t)

	distroYAML, err := LoadDistroWithoutImageTypes("bootc-generic-1")
	require.NoError(err)

	fs, err := disk.NewFSType(d.defaultFs)
	require.NoError(err)

	distroYAML.DefaultFSType = fs // It's very weird that this is required here
	require.NoError(distroYAML.LoadImageTypes())

	for archName, arch := range d.arches {
		darch := arch.(*architecture)
		darch.imageTypes = map[string]distro.ImageType{}
		darch.distro = d // link distro to architecture as well
		require.NotNil(darch)
		for _, imgTypeYaml := range distroYAML.ImageTypes() {
			require.NoError(darch.addBootcImageType(bootcImageType{ImageTypeYAML: imgTypeYaml}))
		}
		d.arches[archName] = darch
	}
}

type manifestTestCase struct {
	config            *blueprint.Blueprint
	imageOptions      distro.ImageOptions
	imageRef          string
	imageType         string
	depsolved         map[string]depsolvednf.DepsolveResult
	containers        map[string][]container.Spec
	expStages         map[string][]string
	notExpectedStages map[string][]string
	err               string
	warnings          []string
}

func NewTestBootcDistro(t *testing.T) *BootcDistro {
	t.Helper()
	distro, err := NewBootc("bootc", &bootc.Info{
		Imgref:        "example.com/containers/distro-bootc:version12",
		ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
		Arch:          "amd64",
		DefaultRootFs: "xfs",
		Size:          100 * datasizes.MiB,
		OSInfo: &osinfo.Info{
			OSRelease: osinfo.OSRelease{
				Name:      "DistroID",
				ID:        "distroID",
				VersionID: "83",
			},
			KernelInfo: &osinfo.KernelInfo{
				Version: "6.17.7-300.fc43.x86_64",
			},
			InitrdModules: []string{"ostree", "livenet", "dmsquash-live"},
		},
	})
	require.NoError(t, err)
	return distro
}

func NewTestBootcImageType(t *testing.T, imgTypeName string) *bootcImageType {
	t.Helper()
	distro := NewTestBootcDistro(t)
	arch, err := distro.GetArch("x86_64")
	require.NoError(t, err)
	imgType, err := arch.GetImageType(imgTypeName)
	require.NoError(t, err)
	return imgType.(*bootcImageType)
}

func TestBootcImageTypeBootModeFromContainerType(t *testing.T) {
	for _, tc := range []struct {
		name          string
		containerType bootc.ContainerType
		unifiedKernel bool
		want          platform.BootMode
	}{
		{"traditional", "vmlinuz", false, platform.BOOT_HYBRID},
		{"uki", "uki", true, platform.BOOT_UEFI},
		{"legacy-inspect-uki", "", true, platform.BOOT_UEFI},
		{"android-aboot", bootc.ContainerTypeAboot, true, platform.BOOT_NONE},
		{"efi-aboot", bootc.ContainerTypeAbootEFI, true, platform.BOOT_UEFI},
	} {
		for _, architecture := range []arch.Arch{arch.ARCH_X86_64, arch.ARCH_AARCH64, arch.ARCH_RISCV64} {
			t.Run(tc.name+"/"+architecture.String(), func(t *testing.T) {
				imageType := NewTestBootcImageType(t, "raw")
				imageType.arch.arch = architecture
				bd := imageType.arch.distro.(*BootcDistro)
				bd.containerType = tc.containerType
				bd.unifiedKernel = tc.unifiedKernel
				want := tc.want
				if (architecture == arch.ARCH_AARCH64 || architecture == arch.ARCH_RISCV64) && tc.containerType == "vmlinuz" {
					want = platform.BOOT_UEFI
				}
				assert.Equal(t, want, imageType.BootMode())
			})
		}
	}
}

func getUserConfig() *blueprint.Blueprint {
	// add a user
	pass := randutil.String(20)
	key := "ssh-ed25519 AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	return &blueprint.Blueprint{
		Customizations: &blueprint.Customizations{
			User: []blueprint.UserCustomization{
				{
					Name:     "tester",
					Password: &pass,
					Key:      &key,
				},
			},
		},
	}
}

func getBootloaderConfig() *blueprint.Blueprint {
	serial := "serial --unit=0 --speed=115200"
	return &blueprint.Blueprint{
		Customizations: &blueprint.Customizations{
			Bootloader: &blueprint.BootloaderCustomization{
				Grub2: &blueprint.Grub2Customization{
					TerminalInput:  []string{"serial", "console"},
					TerminalOutput: []string{"serial", "console"},
					Serial:         &serial,
				},
			},
		},
	}
}

func TestManifestGenerationUserConfig(t *testing.T) {
	userConfig := getUserConfig()
	testCases := map[string]manifestTestCase{
		"qcow2-user": {
			config:    userConfig,
			imageType: "qcow2",
		},
		"pxe-user": {
			config:    userConfig,
			imageType: "pxe-tar-xz",
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			imgType := NewTestBootcImageType(t, tc.imageType)
			require.NotNil(t, imgType)
			_, _, err := imgType.Manifest(tc.config, tc.imageOptions, nil, common.ToPtr(int64(0)))
			assert.NoError(t, err)
		})
	}
}

// Disk images require a container for the build/image pipelines
var containerSpec = container.Spec{
	Source:  "test-container",
	Digest:  "sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
	ImageID: "sha256:1111111111111111111111111111111111111111111111111111111111111111",
}

// diskContainers can be passed to Serialize() to get a minimal disk image
var diskContainers = map[string][]container.Spec{
	"build": {
		containerSpec,
	},
	"image": {
		containerSpec,
	},
	"target": {
		containerSpec,
	},
}

// isoContainers can be passed to Serialize() to get a minimal generic-iso image
var isoContainers = map[string][]container.Spec{
	"build": {
		containerSpec,
	},
	"os-tree": {
		containerSpec,
	},
	"image": {
		containerSpec,
	},
}

// simplified representation of a manifest
type testManifest struct {
	Pipelines []pipeline `json:"pipelines"`
}
type pipeline struct {
	Name   string  `json:"name"`
	Stages []stage `json:"stages"`
}
type stage struct {
	Type string `json:"type"`
}

func checkStages(serialized manifest.OSBuildManifest, pipelineStages map[string][]string, missingStages map[string][]string) error {
	mf := &testManifest{}
	if err := json.Unmarshal(serialized, mf); err != nil {
		return err
	}
	pipelineMap := map[string]pipeline{}
	for _, pl := range mf.Pipelines {
		pipelineMap[pl.Name] = pl
	}

	for plname, stages := range pipelineStages {
		pl, found := pipelineMap[plname]
		if !found {
			return fmt.Errorf("pipeline %q not found", plname)
		}

		stageMap := map[string]bool{}
		for _, stage := range pl.Stages {
			stageMap[stage.Type] = true
		}
		for _, stage := range stages {
			if _, found := stageMap[stage]; !found {
				return fmt.Errorf("pipeline %q - stage %q - not found", plname, stage)
			}
		}
	}

	for plname, stages := range missingStages {
		pl, found := pipelineMap[plname]
		if !found {
			return fmt.Errorf("pipeline %q not found", plname)
		}

		stageMap := map[string]bool{}
		for _, stage := range pl.Stages {
			stageMap[stage.Type] = true
		}
		for _, stage := range stages {
			if _, found := stageMap[stage]; found {
				return fmt.Errorf("pipeline %q - stage %q - found (but should not be)", plname, stage)
			}
		}
	}

	return nil
}

func TestManifestSerialization(t *testing.T) {
	baseConfig := &blueprint.Blueprint{}
	userConfig := getUserConfig()
	testCases := map[string]manifestTestCase{
		"qcow2-base": {
			config:     baseConfig,
			imageType:  "qcow2",
			containers: diskContainers,
			expStages: map[string][]string{
				"build": {"org.osbuild.container-deploy"},
				"image": {
					"org.osbuild.bootc.install-to-filesystem",
				},
			},
			notExpectedStages: map[string][]string{
				"build": {"org.osbuild.rpm"},
				"image": {
					"org.osbuild.users",
				},
			},
		},
		"qcow2-user": {
			config:     userConfig,
			imageType:  "qcow2",
			containers: diskContainers,
			expStages: map[string][]string{
				"build": {"org.osbuild.container-deploy"},
				"image": {
					"org.osbuild.users", // user creation stage when we add users
					"org.osbuild.bootc.install-to-filesystem",
				},
			},
			notExpectedStages: map[string][]string{
				"build": {"org.osbuild.rpm"},
			},
		},
		"qcow2-nocontainer": {
			config:    userConfig,
			imageType: "qcow2",
			err:       `cannot serialize pipeline "build": BuildrootFromContainer: serialization not started`,
		},
		"pxe-base": {
			config:     baseConfig,
			imageType:  "pxe-tar-xz",
			containers: diskContainers,
			expStages: map[string][]string{
				"build": {"org.osbuild.container-deploy"},
				"image": {
					"org.osbuild.bootc.install-to-filesystem",
				},
			},
			notExpectedStages: map[string][]string{
				"build": {"org.osbuild.rpm"},
				"image": {
					"org.osbuild.users",
				},
			},
		},
		"pxe-user": {
			config:     userConfig,
			imageType:  "pxe-tar-xz",
			containers: diskContainers,
			expStages: map[string][]string{
				"build": {"org.osbuild.container-deploy"},
				"image": {
					"org.osbuild.users", // user creation stage when we add users
					"org.osbuild.bootc.install-to-filesystem",
				},
			},
			notExpectedStages: map[string][]string{
				"build": {"org.osbuild.rpm"},
			},
		},
		"pxe-nocontainer": {
			config:    userConfig,
			imageType: "pxe-tar-xz",
			err:       `cannot serialize pipeline "build": BuildrootFromContainer: serialization not started`,
		},
		"qcow2-bootloader-grub2": {
			config:     getBootloaderConfig(),
			imageType:  "qcow2",
			containers: diskContainers,
			expStages: map[string][]string{
				"image": {
					"org.osbuild.bootc.install-to-filesystem",
					"org.osbuild.grub2.d",
				},
			},
		},
		"qcow2-no-bootloader": {
			config:     baseConfig,
			imageType:  "qcow2",
			containers: diskContainers,
			notExpectedStages: map[string][]string{
				"image": {
					"org.osbuild.grub2.d",
				},
			},
		},
	}

	// Use an empty config: only the imgref is required
	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			imgType := NewTestBootcImageType(t, tc.imageType)

			assert := assert.New(t)
			mf, _, err := imgType.Manifest(tc.config, tc.imageOptions, nil, common.ToPtr(int64(0)))
			assert.NoError(err) // this isn't the error we're testing for

			if tc.err != "" {
				_, err := mf.Serialize(tc.depsolved, tc.containers, nil, nil, nil)
				assert.EqualError(err, tc.err)
			} else {
				manifestJson, err := mf.Serialize(tc.depsolved, tc.containers, nil, nil, nil)
				assert.NoError(err)
				assert.NoError(checkStages(manifestJson, tc.expStages, tc.notExpectedStages))
			}
		})
	}
}

func TestBootcDistroGetArch(t *testing.T) {
	imgType := NewTestBootcImageType(t, "qcow2")
	distro := imgType.Arch().Distro()

	arch, err := distro.GetArch("x86_64")
	assert.NoError(t, err)
	assert.Equal(t, arch, imgType.Arch())

	_, err = distro.GetArch("aarch64")
	assert.EqualError(t, err, `requested bootc arch "aarch64" does not match available arches [x86_64]`)
}

func TestManifestGenerationOvaFilename(t *testing.T) {
	bp := getUserConfig()
	imgOptions := distro.ImageOptions{}

	bd := NewTestBootcDistro(t)
	imgType, err := bd.arches["x86_64"].GetImageType("ova")
	assert.NoError(t, err)

	mf, _, err := imgType.Manifest(bp, imgOptions, nil, common.ToPtr(int64(0)))
	assert.NoError(t, err)
	manifestJson, err := mf.Serialize(nil, diskContainers, nil, nil, nil)
	assert.NoError(t, err)
	mani, err := manifesttest.NewManifestFromBytes(manifestJson)
	assert.NoError(t, err)
	archivePipeline := mani.Pipeline("archive")
	assert.NotNil(t, archivePipeline)
	stages := archivePipeline.Stages
	assert.Len(t, stages, 1)
	var tarStageOptions osbuild.TarStageOptions
	err = json.Unmarshal(stages[0].Options, &tarStageOptions)
	assert.NoError(t, err)
	assert.Equal(t, "image.ova", tarStageOptions.Filename)
}

func TestManifestGenerationBlueprintValidation(t *testing.T) {
	imageOptions := distro.ImageOptions{}
	config := &blueprint.Blueprint{
		Customizations: &blueprint.Customizations{
			Repositories: []blueprint.RepositoryCustomization{
				{
					Id: "foo",
				},
			},
		},
	}

	testCases := map[string]manifestTestCase{
		"qcow2-base": {
			config:       config,
			imageOptions: imageOptions,
			imageRef:     "example-img-ref",
			imageType:    "qcow2",
			warnings:     []string{`blueprint validation failed for image type "qcow2": customizations.repositories: not supported`},
		},
		"pxe-base": {
			config:       config,
			imageOptions: imageOptions,
			imageRef:     "example-img-ref",
			imageType:    "pxe-tar-xz",
			warnings:     []string{`blueprint validation failed for image type "pxe-tar-xz": customizations.repositories: not supported`},
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			imgType := NewTestBootcImageType(t, tc.imageType)
			assert := assert.New(t)
			_, warnings, err := imgType.Manifest(config, imageOptions, nil, common.ToPtr(int64(0)))
			if tc.err != "" {
				assert.EqualError(err, tc.err)
			}
			if len(tc.warnings) > 0 {
				assert.Equal(tc.warnings, warnings)
				imgType.arch.distro.(*BootcDistro).sourceInfo.Blueprint = config
				_, warnings, err = imgType.Manifest(nil, imageOptions, nil, common.ToPtr(int64(0)))
				assert.NoError(err)
				assert.Equal(tc.warnings, warnings)
			}
		})
	}
}

func TestBootcExternalBlueprintReplacesEmbeddedDisk(t *testing.T) {
	imgType := NewTestBootcImageType(t, "qcow2")
	imgType.arch.distro.(*BootcDistro).sourceInfo.Blueprint = &blueprint.Blueprint{
		Customizations: &blueprint.Customizations{
			Disk: &blueprint.DiskCustomization{Type: "invalid"},
		},
	}

	_, _, err := imgType.Manifest(nil, distro.ImageOptions{}, nil, nil)
	require.ErrorContains(t, err, "unknown partition table type: invalid")

	_, warnings, err := imgType.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, warnings)
}

func TestManifestGenerationTargetRef(t *testing.T) {
	options := distro.ImageOptions{
		Bootc: &distro.BootcImageOptions{
			TargetRef: "quay.io/example/os:stable",
		},
	}

	t.Run("qcow2", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "qcow2")
		_, _, err := imgType.Manifest(nil, options, nil, nil)
		require.NoError(t, err)
	})

	for _, name := range []string{"anaconda-iso", "bootc-installer", "generic-iso", "ostree-iso", "pxe-tar-xz"} {
		t.Run(name, func(t *testing.T) {
			imgType := NewTestBootcImageType(t, name)
			_, _, err := imgType.Manifest(nil, options, nil, nil)
			require.EqualError(t, err, fmt.Sprintf("bootc target ref is not supported for image type %q", name))
		})
	}
}

func TestManifestGenerationBootloaderValidation(t *testing.T) {
	config := getBootloaderConfig()
	imageOptions := distro.ImageOptions{}

	// bootloader should be accepted for disk images
	t.Run("qcow2-bootloader-accepted", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "qcow2")
		_, warnings, err := imgType.Manifest(config, imageOptions, nil, common.ToPtr(int64(0)))
		assert.NoError(t, err)
		assert.Empty(t, warnings)
	})

	// bootloader should be accepted for raw images
	t.Run("raw-bootloader-accepted", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "raw")
		_, warnings, err := imgType.Manifest(config, imageOptions, nil, common.ToPtr(int64(0)))
		assert.NoError(t, err)
		assert.Empty(t, warnings)
	})
}

func TestBootcInstallerKickstartContentsConflicts(t *testing.T) {
	kickstartOnly := &blueprint.Blueprint{
		Customizations: &blueprint.Customizations{
			Installer: &blueprint.InstallerCustomization{
				Kickstart: &blueprint.Kickstart{Contents: "%include /osbuild-base.ks\n"},
			},
		},
	}

	installerImgOptions := distro.ImageOptions{
		Bootc: &distro.BootcImageOptions{
			InstallerPayloadRef: "registry.example.com/payload:latest",
		},
	}

	t.Run("bootc-installer/kickstart-only", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "bootc-installer")
		_, _, err := imgType.Manifest(kickstartOnly, installerImgOptions, nil, common.ToPtr(int64(0)))
		assert.NoError(t, err)
	})

	t.Run("bootc-installer/kernel-append", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "bootc-installer")
		bp := &blueprint.Blueprint{
			Customizations: &blueprint.Customizations{
				Kernel: &blueprint.KernelCustomization{Append: "console=ttyS0"},
				Installer: &blueprint.InstallerCustomization{
					Kickstart: &blueprint.Kickstart{Contents: "%include /osbuild-base.ks\n"},
				},
			},
		}
		_, _, err := imgType.Manifest(bp, installerImgOptions, nil, common.ToPtr(int64(0)))
		assert.EqualError(t, err,
			`blueprint validation failed for image type "bootc-installer": customizations.installer.kickstart.contents cannot be used with customizations.kernel.append`)
	})

	t.Run("bootc-installer/user", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "bootc-installer")
		bp := &blueprint.Blueprint{
			Customizations: &blueprint.Customizations{
				User: []blueprint.UserCustomization{{Name: "alice"}},
				Installer: &blueprint.InstallerCustomization{
					Kickstart: &blueprint.Kickstart{Contents: "user alice\n"},
				},
			},
		}
		_, _, err := imgType.Manifest(bp, installerImgOptions, nil, common.ToPtr(int64(0)))
		assert.EqualError(t, err,
			`blueprint validation failed for image type "bootc-installer": customizations.installer.kickstart.contents cannot be used with customizations.user`)
	})

	t.Run("bootc-installer/group", func(t *testing.T) {
		imgType := NewTestBootcImageType(t, "bootc-installer")
		bp := &blueprint.Blueprint{
			Customizations: &blueprint.Customizations{
				Group: []blueprint.GroupCustomization{{Name: "wheel"}},
				Installer: &blueprint.InstallerCustomization{
					Kickstart: &blueprint.Kickstart{Contents: "%include /osbuild-base.ks\n"},
				},
			},
		}
		_, _, err := imgType.Manifest(bp, installerImgOptions, nil, common.ToPtr(int64(0)))
		assert.EqualError(t, err,
			`blueprint validation failed for image type "bootc-installer": customizations.installer.kickstart.contents cannot be used with customizations.group`)
	})
}

func TestBootcIsoManifestSerialization(t *testing.T) {
	bd := NewTestBootcDistro(t)
	imgType, err := bd.arches["x86_64"].GetImageType("generic-iso")
	assert.NoError(t, err)

	bp := &blueprint.Blueprint{}
	imgOptions := distro.ImageOptions{}

	mf, _, err := imgType.Manifest(bp, imgOptions, nil, common.ToPtr(int64(0)))
	assert.NoError(t, err)

	manifestJson, err := mf.Serialize(nil, isoContainers, nil, nil, nil)
	assert.NoError(t, err)

	expStages := map[string][]string{
		"build":   {"org.osbuild.container-deploy"},
		"os-tree": {"org.osbuild.container-deploy"},
		"bootiso": {"org.osbuild.xorrisofs"},
	}
	assert.NoError(t, checkStages(manifestJson, expStages, nil))
}

func TestOstreeIsoManifestSerialization(t *testing.T) {
	bd := NewTestBootcDistro(t)
	imgType, err := bd.arches["x86_64"].GetImageType("ostree-iso")
	assert.NoError(t, err)

	bp := &blueprint.Blueprint{}
	imgOptions := distro.ImageOptions{}

	mf, _, err := imgType.Manifest(bp, imgOptions, nil, common.ToPtr(int64(0)))
	assert.NoError(t, err)

	manifestJson, err := mf.Serialize(nil, isoContainers, nil, nil, nil)
	assert.NoError(t, err)

	expStages := map[string][]string{
		"build":        {"org.osbuild.container-deploy"},
		"image":        {"org.osbuild.bootc.install-to-filesystem"},
		"bootc-rootfs": {"org.osbuild.erofs"},
		"efiboot-tree": {"org.osbuild.grub2.iso"},
		"bootiso-tree": {"org.osbuild.ostree.grub2"},
		"bootiso":      {"org.osbuild.xorrisofs"},
	}
	assert.NoError(t, checkStages(manifestJson, expStages, nil))
}

func NewTestBootcDistroAarch64(t *testing.T) *BootcDistro {
	t.Helper()
	distro, err := NewBootc("bootc", &bootc.Info{
		Imgref:        "example.com/containers/distro-bootc:version12",
		ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
		Arch:          "aarch64",
		DefaultRootFs: "xfs",
		Size:          100 * datasizes.MiB,
		OSInfo: &osinfo.Info{
			OSRelease: osinfo.OSRelease{
				Name:      "DistroID",
				ID:        "distroID",
				VersionID: "83",
			},
			KernelInfo: &osinfo.KernelInfo{
				Version: "6.17.7-300.fc43.aarch64",
			},
			InitrdModules: []string{"ostree", "livenet", "dmsquash-live"},
		},
	})
	require.NoError(t, err)
	return distro
}

func TestBootcGenericIsoNoI386OnAarch64(t *testing.T) {
	type testCase struct {
		distro          *BootcDistro
		imageType       string
		archName        string
		hasGrub2Legacy  bool
		hasGrub2Inst    bool
		hasGrub2MBR     bool
		hasEltoritoBoot bool
	}

	testCases := map[string]testCase{
		"generic-iso-x86_64": {
			distro:          NewTestBootcDistro(t),
			imageType:       "generic-iso",
			archName:        "x86_64",
			hasGrub2Legacy:  true,
			hasGrub2Inst:    true,
			hasGrub2MBR:     true,
			hasEltoritoBoot: true,
		},
		"generic-iso-aarch64": {
			distro:          NewTestBootcDistroAarch64(t),
			imageType:       "generic-iso",
			archName:        "aarch64",
			hasGrub2Legacy:  false,
			hasGrub2Inst:    false,
			hasGrub2MBR:     false,
			hasEltoritoBoot: false,
		},
		"ostree-iso-x86_64": {
			distro:          NewTestBootcDistro(t),
			imageType:       "ostree-iso",
			archName:        "x86_64",
			hasGrub2Legacy:  true,
			hasGrub2Inst:    true,
			hasGrub2MBR:     true,
			hasEltoritoBoot: true,
		},
		"ostree-iso-aarch64": {
			distro:          NewTestBootcDistroAarch64(t),
			imageType:       "ostree-iso",
			archName:        "aarch64",
			hasGrub2Legacy:  false,
			hasGrub2Inst:    false,
			hasGrub2MBR:     false,
			hasEltoritoBoot: false,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			imgType, err := tc.distro.arches[tc.archName].GetImageType(tc.imageType)
			require.NoError(t, err)

			mf, _, err := imgType.Manifest(&blueprint.Blueprint{}, distro.ImageOptions{}, nil, common.ToPtr(int64(0)))
			require.NoError(t, err)

			manifestJson, err := mf.Serialize(nil, isoContainers, nil, nil, nil)
			require.NoError(t, err)

			mani, err := manifesttest.NewManifestFromBytes(manifestJson)
			require.NoError(t, err)

			// check bootiso-tree pipeline for legacy BIOS stages
			isoTreePipeline := mani.Pipeline("bootiso-tree")
			require.NotNil(t, isoTreePipeline)

			grub2LegacyStage := isoTreePipeline.Stage("org.osbuild.grub2.iso.legacy")
			if tc.hasGrub2Legacy {
				assert.NotNil(t, grub2LegacyStage, "expected grub2.iso.legacy stage for %s", tc.archName)
			} else {
				assert.Nil(t, grub2LegacyStage, "unexpected grub2.iso.legacy stage for %s", tc.archName)
			}

			grub2InstStage := isoTreePipeline.Stage("org.osbuild.grub2.inst")
			if tc.hasGrub2Inst {
				assert.NotNil(t, grub2InstStage, "expected grub2.inst stage for %s", tc.archName)
			} else {
				assert.Nil(t, grub2InstStage, "unexpected grub2.inst stage for %s", tc.archName)
			}

			// check bootiso pipeline for xorrisofs options
			bootisoPipeline := mani.Pipeline("bootiso")
			require.NotNil(t, bootisoPipeline)
			xorrisoStage := bootisoPipeline.Stage("org.osbuild.xorrisofs")
			require.NotNil(t, xorrisoStage)
			var xorrisoOpts osbuild.XorrisofsStageOptions
			err = json.Unmarshal(xorrisoStage.Options, &xorrisoOpts)
			require.NoError(t, err)

			if tc.hasGrub2MBR {
				assert.Equal(t, "/usr/lib/grub/i386-pc/boot_hybrid.img", xorrisoOpts.Grub2MBR)
			} else {
				assert.Empty(t, xorrisoOpts.Grub2MBR, "unexpected i386-pc grub2 MBR for %s", tc.archName)
			}

			if tc.hasEltoritoBoot {
				require.NotNil(t, xorrisoOpts.Boot)
				assert.Equal(t, "images/eltorito.img", xorrisoOpts.Boot.Image)
			} else {
				assert.Nil(t, xorrisoOpts.Boot, "unexpected BIOS boot entry for %s", tc.archName)
			}
		})
	}
}

func TestContainerSourceLocality(t *testing.T) {
	bd := NewTestBootcDistro(t)
	archi, err := bd.GetArch("x86_64")
	require.NoError(t, err)

	for _, local := range []bool{true, false} {
		for _, imgTypeName := range archi.ListImageTypes() {
			name := fmt.Sprintf("%s-local=%v", imgTypeName, local)
			t.Run(name, func(t *testing.T) {
				imgType, err := archi.GetImageType(imgTypeName)
				require.NoError(t, err)

				// The legacy ISO (anaconda-iso, iso) loads a real distro
				// definition via newDistroYAMLFrom() to find installer
				// packages. The generic test distro doesn't carry real OS
				// release data, so this image type cannot be tested here.
				if imgTypeName == "anaconda-iso" || imgTypeName == "iso" {
					t.Skipf("skipping %s: legacy ISO requires real distro definitions not available in the test distro", imgTypeName)
				}

				imgOptions := distro.ImageOptions{
					Bootc: &distro.BootcImageOptions{
						// InstallerPayloadRef is required by the bootc_iso image
						// type (bootc-installer) but harmlessly ignored by disk and
						// PXE types. For bootc_generic_iso it adds an optional
						// payload container whose locality follows the same flag.
						// Setting it unconditionally keeps the test simple and
						// focused on container source locality.
						InstallerPayloadRef:      "registry.example.com/payload:latest",
						UseRemoteContainerSource: !local,
					},
				}

				mf, _, err := imgType.Manifest(&blueprint.Blueprint{}, imgOptions, nil, common.ToPtr(int64(0)))
				require.NoError(t, err)

				containerSpecs := manifestmock.ResolveContainers(mf.GetContainerSourceSpecs())

				manifestJson, err := mf.Serialize(nil, containerSpecs, nil, nil, nil)
				require.NoError(t, err)

				mani, err := manifesttest.NewManifestFromBytes(manifestJson)
				require.NoError(t, err)

				if local {
					assert.Contains(t, mani.Sources, "org.osbuild.containers-storage")
					assert.NotContains(t, mani.Sources, "org.osbuild.skopeo")
				} else {
					assert.Contains(t, mani.Sources, "org.osbuild.skopeo")
					assert.NotContains(t, mani.Sources, "org.osbuild.containers-storage")
				}
			})
		}
	}
}

func canRunIntegration(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("test needs root")
	}
	if _, err := exec.LookPath("podman"); err != nil {
		t.Skip("test needs installed podman")
	}
	if _, err := exec.LookPath("systemd-detect-virt"); err != nil {
		t.Skip("test needs systemd-detect-virt")
	}
	// exit code "0" means the container is detected
	if err := exec.Command("systemd-detect-virt", "-c", "-q").Run(); err == nil {
		t.Skip("test cannot run inside a container")
	}

}

func genManifest(t *testing.T, imgType distro.ImageType) string {
	t.Helper()
	var bp *blueprint.Blueprint

	repos := []rpmmd.RepoConfig{
		{Id: "not-used", BaseURLs: []string{"not-used"}},
	}
	preManifest, _, err := imgType.Manifest(bp, distro.ImageOptions{}, repos, nil)
	require.NoError(t, err)

	containerSpecs, err := container.NewBlockingResolver(imgType.Arch().Name()).ResolveAll(preManifest.GetContainerSourceSpecs())
	require.NoError(t, err)

	mf, err := preManifest.Serialize(nil, containerSpecs, nil, nil, nil)
	require.NoError(t, err)
	return string(mf)
}

func TestBuildContainerHandling(t *testing.T) {
	canRunIntegration(t)

	extraFiles := map[string]string{
		"/test.md": "Build container handling: base image",
	}
	imgTag := bootctest.NewFakeContainer(t, "bootc", extraFiles)

	extraFilesBuild := map[string]string{
		"/test.md": "Build container handling: build image",
	}
	buildImgTag := bootctest.NewFakeContainer(t, "build", extraFilesBuild)

	for _, withBuildContainer := range []bool{true, false} {
		t.Run(fmt.Sprintf("build-cnt:%v", withBuildContainer), func(t *testing.T) {
			require := require.New(t)

			bootcContainer, err := bootc.NewContainer(imgTag)
			require.NoError(err)
			bootcInfo, err := bootcContainer.ResolveInfo("")
			require.NoError(err)

			distri, err := NewBootc("bootc", bootcInfo)
			require.NoError(err)
			if withBuildContainer {
				buildContainer, err := bootc.NewContainer(buildImgTag)
				require.NoError(err)
				buildInfo, err := buildContainer.ResolveInfo("")
				require.NoError(err)
				err = distri.SetBuildContainer(buildInfo)
				require.NoError(err)
			}

			archi, err := distri.GetArch(arch.Current().String())
			require.NoError(err)
			imgType, err := archi.GetImageType("qcow2")
			assert.NoError(t, err)

			manifestJson := genManifest(t, imgType)
			pipelineNames, err := manifesttest.PipelineNamesFrom([]byte(manifestJson))
			require.NoError(err)
			buildStages, err := manifesttest.StagesForPipeline([]byte(manifestJson), "build")
			require.NoError(err)
			// the bootc container is always pulled
			assert.Contains(t, manifestJson, imgTag)
			if withBuildContainer {
				assert.Contains(t, manifestJson, buildImgTag)
				// validate that the usr/lib/bootc/install/ dir is copied
				assert.Contains(t, manifestJson, "usr/lib/bootc/install/")
				assert.Contains(t, buildStages, "org.osbuild.copy")
				// validate that we have a "target" pipeline for raw content
				assert.Contains(t, pipelineNames, "target")
			} else {
				assert.NotContains(t, manifestJson, buildImgTag)
				assert.NotContains(t, manifestJson, "usr/lib/bootc/install/")
				assert.NotContains(t, buildStages, "org.osbuild.copy")
				assert.NotContains(t, pipelineNames, "target")
			}
		})
	}
}

func TestIntegratedBuildDiskYAML(t *testing.T) {
	canRunIntegration(t)

	diskYAML := `
partition_table:
  type: gpt
  partitions:
    - size: 100_000_000
      payload_type: raw
      payload:
        source_path: /lib/modules/6.17/aboot.img
    - size: 10_000_000_000
      payload_type: filesystem
      payload:
        type: ext4
        mountpoint: /
`
	extraFiles := map[string]string{
		"/usr/lib/bootc-image-builder/disk.yaml": diskYAML,
		"/lib/modules/6.17/aboot.img":            "fake aboot.img content",
	}

	imgTag := bootctest.NewFakeContainer(t, "bootc", extraFiles)

	extraFilesBuild := map[string]string{
		"/test.md": "Integrated build disk YAML",
	}
	buildImgTag := bootctest.NewFakeContainer(t, "build", extraFilesBuild)

	for _, withBuildContainer := range []bool{true, false} {
		t.Run(fmt.Sprintf("build-cnt:%v", withBuildContainer), func(t *testing.T) {
			require := require.New(t)

			bootcContainer, err := bootc.NewContainer(imgTag)
			require.NoError(err)
			bootcInfo, err := bootcContainer.ResolveInfo("")
			require.NoError(err)
			distri, err := NewBootc("bootc", bootcInfo)
			require.NoError(err)
			if withBuildContainer {
				buildContainer, err := bootc.NewContainer(buildImgTag)
				require.NoError(err)
				buildInfo, err := buildContainer.ResolveInfo("")
				require.NoError(err)
				err = distri.SetBuildContainer(buildInfo)
				require.NoError(err)
			}

			archi, err := distri.GetArch(arch.Current().String())
			require.NoError(err)
			imgType, err := archi.GetImageType("qcow2")
			assert.NoError(t, err)

			manifestJson := genManifest(t, imgType)
			mani, err := manifesttest.NewManifestFromBytes([]byte(manifestJson))
			require.NoError(err)
			var stage *manifesttest.Stage
			var refPipeline string
			// The binary file comes from the target bootc
			// container. We mount the target as the build env
			// by default but when using a custom build container
			// we setup a special "target" pipeline that points
			// to the real bootc container. Ensure this is honored.
			if withBuildContainer {
				assert.Equal(t, []string{"target", "build", "image", "qcow2"}, mani.PipelineNames()[:4])

				stage = mani.Pipelines[2].Stage("org.osbuild.write-device")
				assert.NotNil(t, stage)
				refPipeline = "name:target"
			} else {
				stage = mani.Pipelines[1].Stage("org.osbuild.write-device")
				assert.NotNil(t, stage)
				assert.Equal(t, []string{"build", "image", "qcow2"}, mani.PipelineNames()[:3])
				refPipeline = "name:build"
			}
			// check write device stage options
			var opts osbuild.WriteDeviceStageOptions
			err = json.Unmarshal(stage.Options, &opts)
			require.NoError(err)
			assert.Equal(t, osbuild.WriteDeviceStageOptions{From: "input://tree/lib/modules/6.17/aboot.img"}, opts)
			// check write device stage inputs
			var inputs osbuild.PipelineTreeInputs
			err = json.Unmarshal(stage.Inputs, &inputs)
			require.NoError(err)
			expected := osbuild.PipelineTreeInputs{
				"tree": *osbuild.NewTreeInput(refPipeline),
			}
			assert.Equal(t, expected, inputs)
		})
	}
}

func newTestBootcDistroWithExtras(t *testing.T) *BootcDistro {
	t.Helper()
	d, err := NewBootc("bootc", &bootc.Info{
		Imgref:        "example.com/containers/distro-bootc:version12",
		ImageID:       "acf88e518194fac963a1b2e2e4110e38a4ce5fb3fceddd624fae8997d4566930",
		Arch:          "amd64",
		DefaultRootFs: "xfs",
		Size:          100 * datasizes.MiB,
		OSInfo: &osinfo.Info{
			OSRelease: osinfo.OSRelease{
				Name:      "DistroID",
				ID:        "distroID",
				VersionID: "83",
			},
			KernelInfo: &osinfo.KernelInfo{
				Version: "6.17.7-300.fc43.x86_64",
			},
			ExtrasInfo: osinfo.ExtrasInfo{
				Partitions: map[string]osinfo.ExtrasPartitionInfo{
					"boot": {
						Mountpoint:  "/boot",
						Filename:    "boot.img",
						Compression: "xz",
					},
				},
			},
		},
	})
	require.NoError(t, err)
	return d
}

func TestBootcExtrasPartitions(t *testing.T) {
	d := newTestBootcDistroWithExtras(t)

	archi, err := d.GetArch("x86_64")
	require.NoError(t, err)

	imgType, err := archi.GetImageType("qcow2")
	require.NoError(t, err)

	extras := imgType.Extras()
	assert.Equal(t, []string{"partition:boot"}, extras)
}

func TestBootcExtrasNoExtras(t *testing.T) {
	d := NewTestBootcDistro(t)

	archi, err := d.GetArch("x86_64")
	require.NoError(t, err)

	imgType, err := archi.GetImageType("qcow2")
	require.NoError(t, err)

	extras := imgType.Extras()
	assert.Nil(t, extras)
}

func TestBootcExportsWithExtras(t *testing.T) {
	d := newTestBootcDistroWithExtras(t)

	archi, err := d.GetArch("x86_64")
	require.NoError(t, err)

	imgType, err := archi.GetImageType("qcow2")
	require.NoError(t, err)

	exports, extraRefs, err := imgType.ExportsWithExtras([]string{"partition:boot"})
	require.NoError(t, err)

	assert.Contains(t, exports, "partition-boot-xz")
	assert.Contains(t, extraRefs, "partition-boot-xz")
	assert.Equal(t, distro.ExtraRef{Type: "partition", Name: "boot"}, extraRefs["partition-boot-xz"])
}

func TestBootcExportsWithExtrasRejectsUnknown(t *testing.T) {
	d := newTestBootcDistroWithExtras(t)

	archi, err := d.GetArch("x86_64")
	require.NoError(t, err)

	imgType, err := archi.GetImageType("qcow2")
	require.NoError(t, err)

	_, _, err = imgType.ExportsWithExtras([]string{"partition:nonexistent"})
	assert.ErrorContains(t, err, `unknown extra "partition:nonexistent"`)
}

func TestBootcExportsWithExtrasRejectsSysext(t *testing.T) {
	d := newTestBootcDistroWithExtras(t)

	archi, err := d.GetArch("x86_64")
	require.NoError(t, err)

	imgType, err := archi.GetImageType("qcow2")
	require.NoError(t, err)

	_, _, err = imgType.ExportsWithExtras([]string{"sysext:nginx"})
	assert.ErrorContains(t, err, `unsupported extra type "sysext" for bootc images`)
}
