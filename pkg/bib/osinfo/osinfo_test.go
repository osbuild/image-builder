package osinfo

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/osbuild/image-builder/pkg/disk"
	"github.com/osbuild/image-builder/pkg/olog"
	"github.com/osbuild/image-builder/pkg/osbuild"
)

func writeOSRelease(t *testing.T, root, id, versionID, name, platformID, variantID, idLike string) {
	t.Helper()

	err := os.MkdirAll(path.Join(root, "etc"), 0755)
	require.NoError(t, err)

	var buf string
	if id != "" {
		buf += "ID=" + id + "\n"
	}
	if versionID != "" {
		buf += "VERSION_ID=" + versionID + "\n"
	}
	if name != "" {
		buf += "NAME=" + name + "\n"
	}
	if platformID != "" {
		buf += "PLATFORM_ID=" + platformID + "\n"
	}
	if variantID != "" {
		buf += "VARIANT_ID=" + variantID + "\n"
	}
	if idLike != "" {
		buf += "ID_LIKE=" + idLike + "\n"
	}

	err = os.WriteFile(path.Join(root, "etc/os-release"), []byte(buf), 0644)
	require.NoError(t, err)
}

func createBootupdEFI(t *testing.T, root, uefiVendor string) {
	t.Helper()

	err := os.MkdirAll(path.Join(root, "usr/lib/bootupd/updates/EFI/BOOT"), 0755)
	require.NoError(t, err)
	err = os.Mkdir(path.Join(root, "usr/lib/bootupd/updates/EFI", uefiVendor), 0755)
	require.NoError(t, err)
}

func createImageCustomization(t *testing.T, root, custType string, variant ...string) {
	t.Helper()

	bibDir := path.Join(root, "usr/lib/bootc-image-builder/")
	if len(variant) > 0 && variant[0] != "" {
		bibDir = path.Join(root, "usr/lib/bootc-image-builder/variant.d", variant[0])
	}
	err := os.MkdirAll(bibDir, 0755)
	require.NoError(t, err)

	var buf string
	var filename string
	switch custType {
	case "json":
		buf = `{
			"customizations": {
				"disk": {
					"partitions": [
						{
							"label": "var",
							"mountpoint": "/var",
							"fs_type": "ext4",
							"minsize": "3 GiB",
							"part_type": "01234567-89ab-cdef-0123-456789abcdef"
							}
					]
				}
			}
		}`
		filename = "config.json"
	case "toml":
		buf = `[[customizations.disk.partitions]]
label = "var"
mountpoint = "/var"
fs_type = "ext4"
minsize = "3 GiB"
part_type = "01234567-89ab-cdef-0123-456789abcdef"
`
		filename = "config.toml"
	case "broken":
		buf = "{"
		filename = "config.json"
	default:
		t.Errorf("unsupported customization type %s", custType)
	}

	err = os.WriteFile(path.Join(bibDir, filename), []byte(buf), 0644)
	require.NoError(t, err)
}

func TestLoadInfo(t *testing.T) {
	cases := []struct {
		desc       string
		id         string
		versionID  string
		name       string
		uefiVendor string
		platformID string
		variantID  string
		idLike     string
		custType   string
		errorStr   string
	}{
		{"happy", "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos", "", "json", ""},
		{"happy-no-uefi", "fedora", "40", "Fedora Linux", "", "platform:f40", "coreos", "", "json", ""},
		{"happy-no-variant_id", "fedora", "40", "Fedora Linux", "", "platform:f40", "", "", "json", ""},
		{"happy-no-id", "fedora", "43", "Fedora Linux", "fedora", "", "", "", "json", ""},
		{"happy-with-id-like", "centos", "9", "CentOS Stream", "", "platform:el9", "", "rhel fedora", "json", ""},
		{"happy-no-cust", "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos", "", "", ""},
		{"happy-toml", "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos", "", "toml", ""},
		{"sad-no-id", "", "40", "Fedora Linux", "fedora", "platform:f40", "", "", "json", "missing ID in os-release"},
		{"sad-no-id", "fedora", "", "Fedora Linux", "fedora", "platform:f40", "", "", "json", "missing VERSION_ID in os-release"},
		{"sad-no-id", "fedora", "40", "", "fedora", "platform:f40", "", "", "json", "missing NAME in os-release"},
		{"sad-broken-json", "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos", "", "broken", "cannot decode \"usr/lib/bootc-image-builder/config.json\": unexpected EOF"},
	}

	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			root := t.TempDir()
			writeOSRelease(t, root, c.id, c.versionID, c.name, c.platformID, c.variantID, c.idLike)
			if c.uefiVendor != "" {
				createBootupdEFI(t, root, c.uefiVendor)

			}
			if c.custType != "" {
				createImageCustomization(t, root, c.custType)

			}

			info, err := Load(os.DirFS(root), "")

			if c.errorStr != "" {
				require.EqualError(t, err, strings.ReplaceAll(c.errorStr, "$ROOT", root))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.id, info.OSRelease.ID)
			assert.Equal(t, c.versionID, info.OSRelease.VersionID)
			assert.Equal(t, c.name, info.OSRelease.Name)
			assert.Equal(t, c.uefiVendor, info.UEFIVendor)
			assert.Equal(t, c.platformID, info.OSRelease.PlatformID)
			assert.Equal(t, c.variantID, info.OSRelease.VariantID)
			if c.custType != "" {
				require.NotNil(t, info.Blueprint)
				require.NotNil(t, info.Blueprint.Customizations)
				assert.NotNil(t, info.Blueprint.Customizations.Disk)
				assert.NotEmpty(t, info.Blueprint.Customizations.Disk.Partitions)
				part := info.Blueprint.Customizations.Disk.Partitions[0]
				assert.Equal(t, part.Label, "var")
				assert.Equal(t, part.MinSize, uint64(3*1024*1024*1024))
				assert.Equal(t, part.FSType, "ext4")
				assert.Equal(t, part.Mountpoint, "/var")
				// TODO: Validate part.PartType when it is fixed
			} else {
				assert.Nil(t, info.Blueprint)
			}
			if c.idLike == "" {
				assert.Equal(t, len(info.OSRelease.IDLike), 0)
			} else {
				expected := strings.Split(c.idLike, " ")
				assert.Equal(t, expected, info.OSRelease.IDLike)
			}
		})
	}
}

var testCustomizationJSON = `{
	"name": "Embedded",
	"customizations": {
		"disk": {
			"partitions": [
				{
					"label": "var",
					"mountpoint": "/var",
					"fs_type": "ext4",
					"minsize": "3 GiB"
				}
			]
		}
	}
}`

func TestLoadInfoVariantCustomization(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "platform:f40", "coreos", "")
	createBootupdEFI(t, root, "fedora")

	variantDir := path.Join(root, "usr/lib/image-builder/bootc/variant.d/myvariant")
	require.NoError(t, os.MkdirAll(variantDir, 0755))
	require.NoError(t, os.WriteFile(path.Join(variantDir, "blueprint.json"), []byte(testCustomizationJSON), 0644))

	info, err := Load(os.DirFS(root), "myvariant")
	require.NoError(t, err)
	require.NotNil(t, info.Blueprint)
	assert.Equal(t, "Embedded", info.Blueprint.Name)
	require.NotNil(t, info.Blueprint.Customizations)
	require.NotNil(t, info.Blueprint.Customizations.Disk)
	require.NotEmpty(t, info.Blueprint.Customizations.Disk.Partitions)
	assert.Equal(t, "var", info.Blueprint.Customizations.Disk.Partitions[0].Label)
}

func TestLoadInfoVariantFallback(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "platform:f40", "coreos", "")
	createBootupdEFI(t, root, "fedora")

	baseDir := path.Join(root, "usr/lib/image-builder/bootc")
	require.NoError(t, os.MkdirAll(baseDir, 0755))
	require.NoError(t, os.WriteFile(path.Join(baseDir, "blueprint.json"), []byte(testCustomizationJSON), 0644))

	variantDir := path.Join(baseDir, "variant.d/myvariant")
	require.NoError(t, os.MkdirAll(variantDir, 0755))

	info, err := Load(os.DirFS(root), "myvariant")
	require.NoError(t, err)
	require.NotNil(t, info.Blueprint)
	assert.Equal(t, "Embedded", info.Blueprint.Name)
	require.NotNil(t, info.Blueprint.Customizations)
	require.NotNil(t, info.Blueprint.Customizations.Disk)
	require.NotEmpty(t, info.Blueprint.Customizations.Disk.Partitions)
	assert.Equal(t, "var", info.Blueprint.Customizations.Disk.Partitions[0].Label)
}

func TestLoadInfoKernel(t *testing.T) {
	type testCase struct {
		desc     string
		dirs     []string
		files    []string
		expected *KernelInfo
	}

	cases := []testCase{
		// Incorrect kernel trees
		{"nodir", []string{}, []string{"not-a-dir"}, nil},
		{"novmlinuz", []string{"6.15.9-201.fc42.x86_64"}, []string{}, nil},
		{"novmlinuz2", []string{"6.15.9-201.fc42.x86_64", "6.14.11-300.fc42.x86_64"}, []string{"not-a-dir"}, nil},
		{"novmlinuz3", []string{"6.15.9-201.fc42.x86_64", "6.14.11-300.fc42.x86_64"}, []string{"6.15.9-201.fc42.x86_64/not-vmlinuz"}, nil},
		// Correct kernel trees
		{"noaboot", []string{"6.15.9-201.fc42.x86_64"}, []string{"6.15.9-201.fc42.x86_64/vmlinuz"}, &KernelInfo{"6.15.9-201.fc42.x86_64", false}},
		{"aboot", []string{"6.15.9-201.fc42.x86_64"}, []string{"6.15.9-201.fc42.x86_64/vmlinuz", "6.15.9-201.fc42.x86_64/aboot.img"}, &KernelInfo{"6.15.9-201.fc42.x86_64", true}},
		{"severaldirs", []string{"6.15.9-201.fc42.x86_64", "6.14.11-300.fc42.x86_64"}, []string{"6.14.11-300.fc42.x86_64/vmlinuz"}, &KernelInfo{"6.14.11-300.fc42.x86_64", false}},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			root := t.TempDir()
			baseDir := path.Join(root, "usr/lib/modules")
			require.NoError(t, os.MkdirAll(baseDir, 0755))
			for _, dir := range c.dirs {
				dirPath := path.Join(baseDir, dir)
				require.NoError(t, os.MkdirAll(dirPath, 0755))
			}
			for _, file := range c.files {
				filePath := path.Join(baseDir, file)
				require.NoError(t, os.WriteFile(filePath, nil, 0644))
			}
			info, err := readKernelInfo(os.DirFS(root))
			if c.expected == nil {
				require.Error(t, err)
				assert.Nil(t, info)
			} else {
				require.NoError(t, err)
				assert.Equal(t, info, c.expected)
			}
		})
	}
}

var fakePartitionTableYAML = `
.common:
  partitioning:
    guids:
      - &bios_boot_partition_guid "21686148-6449-6E6F-744E-656564454649"

partition_table:
  type: "gpt"
  partitions:
    - &bios_boot_partition
      size: 1 MiB
      uuid: 2866630c-0c7e-469c-bc82-c458e3fd6223
      bootable: true
      type: *bios_boot_partition_guid
`

func createPartitionTable(t *testing.T, root, fakePartitionTableYAML string, dest string) {
	t.Helper()

	dst := path.Join(root, dest)
	err := os.MkdirAll(path.Dir(dst), 0755)
	require.NoError(t, err)
	err = os.WriteFile(dst, []byte(fakePartitionTableYAML), 0644)
	require.NoError(t, err)
}

func TestLoadInfoPartitionTableHappy(t *testing.T) {
	dests := []string{
		"/usr/lib/bootc-image-builder/disk.yaml",
		"/usr/lib/image-builder/bootc/disk.yaml",
	}

	for _, dest := range dests {
		root := t.TempDir()
		writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
		createPartitionTable(t, root, fakePartitionTableYAML, dest)

		info, err := Load(os.DirFS(root), "")
		require.NoError(t, err)
		assert.Equal(t, &disk.PartitionTable{
			Type: disk.PT_GPT,
			Partitions: []disk.Partition{
				{
					Bootable: true,
					Size:     1 * datasizes.MiB,
					Type:     "21686148-6449-6E6F-744E-656564454649",
					UUID:     "2866630c-0c7e-469c-bc82-c458e3fd6223",
				},
			},
		}, info.PartitionTable)
	}
}

func TestLoadInfoPartitionTableSad(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
	createPartitionTable(t, root, "@invalidYAML", "/usr/lib/bootc-image-builder/disk.yaml")

	_, err := Load(os.DirFS(root), "")
	assert.EqualError(t, err, `cannot parse disk definitions from "usr/lib/bootc-image-builder/disk.yaml": yaml: found character that cannot start any token`)
}

var fakeLUKSPartitionTableYAML = `
partition_table:
  type: "gpt"
  partitions:
    - size: 10 GiB
      type: "0FC63DAF-8483-4772-8E79-3D69D8477DE4"
      payload_type: "luks"
      payload:
        passphrase: "osbuild"
        uuid: "fb180daf-48a7-4ee0-b10d-394651850fd4"
        pbkdf: %s
        payload_type: "filesystem"
        payload:
          type: "ext4"
          mountpoint: "/"
`

func TestLoadInfoPartitionTableLUKSDefaults(t *testing.T) {
	for _, tc := range []struct {
		desc     string
		pbkdf    string
		expected disk.Argon2id
	}{
		{"omitted", "{iterations: 4}", disk.Argon2id{Iterations: 4, Memory: 32, Parallelism: 1}},
		{"memory-only", "{iterations: 4, memory: 64}", disk.Argon2id{Iterations: 4, Memory: 64, Parallelism: 1}},
		{"parallelism-only", "{iterations: 4, parallelism: 2}", disk.Argon2id{Iterations: 4, Memory: 32, Parallelism: 2}},
		{"explicit", "{iterations: 4, memory: 64, parallelism: 2}", disk.Argon2id{Iterations: 4, Memory: 64, Parallelism: 2}},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			root := t.TempDir()
			writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
			createPartitionTable(t, root, fmt.Sprintf(fakeLUKSPartitionTableYAML, tc.pbkdf), "/usr/lib/image-builder/bootc/disk.yaml")

			info, err := Load(os.DirFS(root), "")
			require.NoError(t, err)
			luks, ok := info.PartitionTable.Partitions[0].Payload.(*disk.LUKSContainer)
			require.True(t, ok)
			assert.Equal(t, tc.expected, luks.PBKDF)
			assert.NotPanics(t, func() {
				osbuild.GenDeviceCreationStages(info.PartitionTable, "disk.raw")
			})
		})
	}
}

func TestLoadInfoDiskYamlWithoutPartitionTable(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
	createPartitionTable(t, root, "mount_configuration: units\n", "/usr/lib/image-builder/bootc/disk.yaml")

	info, err := Load(os.DirFS(root), "")
	require.NoError(t, err)
	assert.Nil(t, info.PartitionTable)
	assert.Equal(t, osbuild.MOUNT_CONFIGURATION_UNITS, *info.MountConfiguration)
}

func TestLoadInfoRootfsSizeMultiplier(t *testing.T) {
	for _, tc := range []struct {
		desc     string
		yaml     string
		expected *float64
	}{
		{"omitted", "mount_configuration: units\n", nil},
		{"explicit zero", "rootfs_size_multiplier: 0\n", common.ToPtr(0.0)},
		{"explicit value", "rootfs_size_multiplier: 1.5\n", common.ToPtr(1.5)},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			root := t.TempDir()
			writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
			createPartitionTable(t, root, tc.yaml, "/usr/lib/image-builder/bootc/disk.yaml")

			info, err := Load(os.DirFS(root), "")
			require.NoError(t, err)
			assert.Equal(t, tc.expected, info.RootfsSizeMultiplier)
		})
	}
}

func TestLoadInfoDiskYamlLog(t *testing.T) {
	for _, tc := range []struct {
		desc    string
		dests   []string
		variant string
		logged  string
	}{
		{"none", nil, "", ""},
		{"default", []string{"usr/lib/image-builder/bootc/disk.yaml"}, "", "usr/lib/image-builder/bootc/disk.yaml"},
		{"variant", []string{"usr/lib/image-builder/bootc/disk.yaml", "usr/lib/image-builder/bootc/variant.d/v1/disk.yaml"}, "v1", "usr/lib/image-builder/bootc/variant.d/v1/disk.yaml"},
		{"variant-fallback", []string{"usr/lib/image-builder/bootc/disk.yaml"}, "v1", "usr/lib/image-builder/bootc/disk.yaml"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			root := t.TempDir()
			writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")
			if tc.variant != "" {
				require.NoError(t, os.MkdirAll(path.Join(root, "usr/lib/image-builder/bootc/variant.d", tc.variant), 0755))
			}
			for _, dest := range tc.dests {
				createPartitionTable(t, root, fakePartitionTableYAML, dest)
			}

			var buf bytes.Buffer
			olog.SetDefault(log.New(&buf, "", 0))
			defer olog.SetDefault(nil)

			_, err := Load(os.DirFS(root), tc.variant)
			require.NoError(t, err)

			if tc.logged == "" {
				assert.NotContains(t, buf.String(), "disk definitions")
				return
			}
			assert.Contains(t, buf.String(), "found disk definitions in /"+tc.logged+"\n")
			assert.Equal(t, 1, strings.Count(buf.String(), "found disk definitions"))
		})
	}
}

var fakeISOYAML = `
label: "My-ISO"
kernel_args:
- "root=live:CDLABEL=My-ISO"
- "foo"
grub2:
  default: 5
  timeout: 30
  entries:
    - name: "My First Entry"
      linux: "/foo"
      initrd: "/bar"
    - name: "My Second Entry"
      linux: "/bar"
      initrd: "/foo"
`

func createISO(t *testing.T, root, fakeISOYAML string, dest string) {
	t.Helper()

	dst := path.Join(root, dest)
	err := os.MkdirAll(path.Dir(dst), 0755)
	require.NoError(t, err)
	err = os.WriteFile(dst, []byte(fakeISOYAML), 0644)
	require.NoError(t, err)
}

func TestLoadInfoISOHappy(t *testing.T) {
	dests := []string{
		"/usr/lib/bootc-image-builder/iso.yaml",
		"/usr/lib/image-builder/bootc/iso.yaml",
	}

	for _, dest := range dests {
		root := t.TempDir()
		writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
		createISO(t, root, fakeISOYAML, dest)

		info, err := Load(os.DirFS(root), "")
		require.NoError(t, err)

		assert.Equal(t, "My-ISO", info.ISOInfo.Label)
		assert.Equal(t, []string{"root=live:CDLABEL=My-ISO", "foo"}, info.ISOInfo.KernelArgs)

		assert.Equal(t, 30, *info.ISOInfo.Grub2.Timeout)
		assert.Equal(t, 5, *info.ISOInfo.Grub2.Default)

		assert.Equal(t, 2, len(info.ISOInfo.Grub2.Entries))

		assert.Equal(t, "My First Entry", info.ISOInfo.Grub2.Entries[0].Name)
		assert.Equal(t, "/foo", info.ISOInfo.Grub2.Entries[0].Linux)
		assert.Equal(t, "/bar", info.ISOInfo.Grub2.Entries[0].Initrd)

		assert.Equal(t, "My Second Entry", info.ISOInfo.Grub2.Entries[1].Name)
		assert.Equal(t, "/bar", info.ISOInfo.Grub2.Entries[1].Linux)
		assert.Equal(t, "/foo", info.ISOInfo.Grub2.Entries[1].Initrd)
	}
}

func TestLoadInfoISOSad(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
	createISO(t, root, "@invalidYAML", "/usr/lib/bootc-image-builder/iso.yaml")

	_, err := Load(os.DirFS(root), "")
	assert.EqualError(t, err, `cannot parse iso definitions from "usr/lib/bootc-image-builder/iso.yaml": yaml: found character that cannot start any token`)
}

var fakeExtrasYAML = `
partitions:
  boot:
    mountpoint: /boot
    filename: boot.img
    compression: xz
  data:
    mountpoint: /var/data
`

func createExtras(t *testing.T, root, fakeExtrasYAML string, dest string) {
	t.Helper()

	dst := path.Join(root, dest)
	err := os.MkdirAll(path.Dir(dst), 0755)
	require.NoError(t, err)
	err = os.WriteFile(dst, []byte(fakeExtrasYAML), 0644)
	require.NoError(t, err)
}

func TestLoadInfoExtrasHappy(t *testing.T) {
	dests := []string{
		"/usr/lib/bootc-image-builder/extras.yaml",
		"/usr/lib/image-builder/bootc/extras.yaml",
	}

	for _, dest := range dests {
		root := t.TempDir()
		writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
		createExtras(t, root, fakeExtrasYAML, dest)

		info, err := Load(os.DirFS(root), "")
		require.NoError(t, err)

		require.Len(t, info.ExtrasInfo.Partitions, 2)

		boot := info.ExtrasInfo.Partitions["boot"]
		assert.Equal(t, "/boot", boot.Mountpoint)
		assert.Equal(t, "boot.img", boot.Filename)
		assert.Equal(t, "xz", boot.Compression)

		data := info.ExtrasInfo.Partitions["data"]
		assert.Equal(t, "/var/data", data.Mountpoint)
		assert.Equal(t, "", data.Filename)
		assert.Equal(t, "", data.Compression)
	}
}

func TestLoadInfoExtrasSad(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
	createExtras(t, root, "@invalidYAML", "/usr/lib/bootc-image-builder/extras.yaml")

	_, err := Load(os.DirFS(root), "")
	assert.EqualError(t, err, `cannot parse extras definitions from "usr/lib/bootc-image-builder/extras.yaml": yaml: found character that cannot start any token`)
}

func TestLoadInfoExtrasNotPresent(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")

	info, err := Load(os.DirFS(root), "")
	require.NoError(t, err)

	assert.Nil(t, info.ExtrasInfo.Partitions)
}

func TestLoadInfoUEFIVendorSearchPath(t *testing.T) {
	root := t.TempDir()

	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")
	err := os.MkdirAll(path.Join(root, "usr/lib/efi/shim/1.64/EFI/fedora"), 0755)
	assert.NoError(t, err)

	info, err := Load(os.DirFS(root), "")
	assert.NoError(t, err)
	assert.Equal(t, "fedora", info.UEFIVendor)
}

func TestLoadInfoOldPrefixWarning(t *testing.T) {
	for _, tc := range []struct {
		desc    string
		dirs    []string
		warning bool
	}{
		{"old-prefix-only", []string{"usr/lib/bootc-image-builder"}, true},
		{"both-prefixes", []string{"usr/lib/image-builder/bootc", "usr/lib/bootc-image-builder"}, true},
		{"new-prefix-only", []string{"usr/lib/image-builder/bootc"}, false},
		{"no-prefix", nil, false},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			root := t.TempDir()
			writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

			for _, dir := range tc.dirs {
				require.NoError(t, os.MkdirAll(path.Join(root, dir), 0755))
			}

			var buf bytes.Buffer
			olog.SetDefault(log.New(&buf, "", 0))
			defer olog.SetDefault(nil)

			_, err := Load(os.DirFS(root), "")
			require.NoError(t, err)

			if tc.warning {
				assert.Contains(t, buf.String(), "usr/lib/bootc-image-builder")
				assert.Contains(t, buf.String(), "deprecated")
			} else {
				assert.NotContains(t, buf.String(), "deprecated")
			}
		})
	}
}

func TestNewPrefixNoFallback(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "fedora", "platform:f40", "coreos")

	err := os.MkdirAll(path.Join(root, "usr/lib/image-builder/bootc"), 0755)
	require.NoError(t, err)

	createPartitionTable(t, root, fakePartitionTableYAML, "/usr/lib/bootc-image-builder/disk.yaml")

	info, err := Load(os.DirFS(root), "")
	require.NoError(t, err)

	// old prefix disk.yaml must NOT be picked up since the new prefix exists
	assert.Nil(t, info.PartitionTable)

}

func TestHasModules(t *testing.T) {
	type testCase struct {
		desc    string
		info    Info
		modules []string
		result  bool
		err     error
	}

	cases := []testCase{
		{"both empty", Info{}, []string{}, true, nil},
		{"empty initrd",
			Info{},
			[]string{"livenet"},
			false, fmt.Errorf("The initrd module list is empty")},
		{"empty request",
			Info{InitrdModules: []string{"livenet"}},
			[]string{},
			true, nil},
		{"missing module",
			Info{InitrdModules: []string{"qemu", "livenet"}},
			[]string{"livenet", "dmsquash-live"},
			false, nil},
		{"modules ok",
			Info{InitrdModules: []string{"qemu", "livenet", "dmsquash-live"}},
			[]string{"livenet", "dmsquash-live"},
			true, nil},
	}
	for _, c := range cases {
		t.Run(c.desc, func(t *testing.T) {
			r, err := c.info.HasModules(c.modules)
			assert.Equal(t, c.result, r)
			assert.Equal(t, err, c.err)
		})
	}
}

func TestListVariants(t *testing.T) {
	t.Run("no-variant-dir", func(t *testing.T) {
		root := t.TempDir()
		variants, err := ListVariants(os.DirFS(root))
		require.NoError(t, err)
		assert.Empty(t, variants)
	})

	t.Run("with-variants", func(t *testing.T) {
		root := t.TempDir()
		variantDir := path.Join(root, "usr/lib/image-builder/bootc/variant.d")
		require.NoError(t, os.MkdirAll(path.Join(variantDir, "btrfs"), 0755))
		require.NoError(t, os.MkdirAll(path.Join(variantDir, "secure-execution"), 0755))
		// files should be ignored
		require.NoError(t, os.WriteFile(path.Join(variantDir, "not-a-variant"), nil, 0644))

		variants, err := ListVariants(os.DirFS(root))
		require.NoError(t, err)
		assert.Equal(t, []string{"btrfs", "secure-execution"}, variants)
	})

	t.Run("old-prefix-ignored-when-new-exists", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(path.Join(root, "usr/lib/image-builder/bootc/variant.d/plain"), 0755))
		require.NoError(t, os.MkdirAll(path.Join(root, "usr/lib/bootc-image-builder/variant.d/plain"), 0755))
		require.NoError(t, os.MkdirAll(path.Join(root, "usr/lib/bootc-image-builder/variant.d/extra"), 0755))

		variants, err := ListVariants(os.DirFS(root))
		require.NoError(t, err)
		assert.Equal(t, []string{"plain"}, variants)
	})

	t.Run("falls-back-to-old-prefix", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(path.Join(root, "usr/lib/bootc-image-builder/variant.d/legacy"), 0755))

		variants, err := ListVariants(os.DirFS(root))
		require.NoError(t, err)
		assert.Equal(t, []string{"legacy"}, variants)
	})
}

func TestLoadVariantNotFound(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

	_, err := Load(os.DirFS(root), "nonexistent")
	assert.EqualError(t, err, `variant "nonexistent" not found`)
}

func TestLoadVariantDiskYaml(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

	// Create default disk.yaml
	createPartitionTable(t, root, fakePartitionTableYAML, "/usr/lib/image-builder/bootc/disk.yaml")

	// Create variant with a different disk.yaml
	variantDiskYAML := `
partition_table:
  type: "gpt"
  partitions:
    - size: 2 MiB
      uuid: 11111111-1111-1111-1111-111111111111
      bootable: false
`
	createPartitionTable(t, root, variantDiskYAML, "/usr/lib/image-builder/bootc/variant.d/test-variant/disk.yaml")

	// Without variant: should get default
	info, err := Load(os.DirFS(root), "")
	require.NoError(t, err)
	assert.Equal(t, datasizes.Size(1*datasizes.MiB), info.PartitionTable.Partitions[0].Size)

	// With variant: should get variant's disk.yaml
	info, err = Load(os.DirFS(root), "test-variant")
	require.NoError(t, err)
	assert.Equal(t, datasizes.Size(2*datasizes.MiB), info.PartitionTable.Partitions[0].Size)
}

func TestLoadVariantFallback(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

	// Create default disk.yaml and iso.yaml
	createPartitionTable(t, root, fakePartitionTableYAML, "/usr/lib/image-builder/bootc/disk.yaml")
	createISO(t, root, fakeISOYAML, "/usr/lib/image-builder/bootc/iso.yaml")

	// Create variant with only disk.yaml (no iso.yaml)
	variantDiskYAML := `
partition_table:
  type: "gpt"
  partitions:
    - size: 2 MiB
      uuid: 11111111-1111-1111-1111-111111111111
      bootable: false
`
	createPartitionTable(t, root, variantDiskYAML, "/usr/lib/image-builder/bootc/variant.d/disk-only/disk.yaml")

	// Variant overrides disk.yaml but falls back to default iso.yaml
	info, err := Load(os.DirFS(root), "disk-only")
	require.NoError(t, err)
	assert.Equal(t, datasizes.Size(2*datasizes.MiB), info.PartitionTable.Partitions[0].Size)
	assert.Equal(t, "My-ISO", info.ISOInfo.Label)
}

func TestLoadVariantExtrasYaml(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

	// Create default extras.yaml with two partitions
	createExtras(t, root, fakeExtrasYAML, "/usr/lib/image-builder/bootc/extras.yaml")

	// Create variant with a different extras.yaml (single partition, different values)
	variantExtrasYAML := `
partitions:
  rootfs:
    mountpoint: /
    filename: rootfs.img
    compression: zstd
`
	createExtras(t, root, variantExtrasYAML, "/usr/lib/image-builder/bootc/variant.d/test-variant/extras.yaml")

	// Without variant: should get default (2 partitions)
	info, err := Load(os.DirFS(root), "")
	require.NoError(t, err)
	require.Len(t, info.ExtrasInfo.Partitions, 2)
	assert.Equal(t, "/boot", info.ExtrasInfo.Partitions["boot"].Mountpoint)

	// With variant: should get variant's extras.yaml (1 partition)
	info, err = Load(os.DirFS(root), "test-variant")
	require.NoError(t, err)
	require.Len(t, info.ExtrasInfo.Partitions, 1)
	rootfs := info.ExtrasInfo.Partitions["rootfs"]
	assert.Equal(t, "/", rootfs.Mountpoint)
	assert.Equal(t, "rootfs.img", rootfs.Filename)
	assert.Equal(t, "zstd", rootfs.Compression)
}

func TestLoadVariantExtrasYamlFallback(t *testing.T) {
	root := t.TempDir()
	writeOSRelease(t, root, "fedora", "40", "Fedora Linux", "", "", "")

	// Create default extras.yaml
	createExtras(t, root, fakeExtrasYAML, "/usr/lib/image-builder/bootc/extras.yaml")

	// Create variant directory with only disk.yaml (no extras.yaml)
	createPartitionTable(t, root, fakePartitionTableYAML, "/usr/lib/image-builder/bootc/variant.d/no-extras/disk.yaml")

	// Variant without extras.yaml should fall back to default extras
	info, err := Load(os.DirFS(root), "no-extras")
	require.NoError(t, err)
	require.Len(t, info.ExtrasInfo.Partitions, 2)
	assert.Equal(t, "/boot", info.ExtrasInfo.Partitions["boot"].Mountpoint)
}
