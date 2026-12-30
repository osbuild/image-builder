# Sources of Configuration

In `bootc`-land it is preferred for the source of truth to be the container itself. For `image-builder` that means that certain instructions can be stored inside the container and will be used by `image-builder` when present. We get various bits and bobs from different places . This page describes what we get from where.

## `bootc print-config`

## Filesystem

`image-builder` will use several files with different purposes from the container filesystem if they exist. These files are expected to exist in the `/usr/lib/image-builder/bootc` directory.

For historical reasons `image-builder` will also see if these files exist in the `/usr/lib/bootc-image-builder` directory. The `/usr/lib/image-builder/bootc` directory has preference and any containers using the `/usr/lib/bootc-image-builder` path should be changed to use `/usr/lib/image-builder/bootc` instead.

> [!IMPORTANT]
> The prefix is resolved once, not per file. If the `/usr/lib/image-builder/bootc` directory exists, all files are read from there and the old `/usr/lib/bootc-image-builder` directory is never consulted. There is no per-file fallback between the two prefixes. If you have a mix of files across both directories, move everything to `/usr/lib/image-builder/bootc`.

### `disk.yaml`

A YAML file containing the partition layout to use when turning the container image into a disk image. The canonical location for this file is `/usr/lib/image-builder/bootc/disk.yaml`.

If present this will replace the base partition tables that `image-builder` uses during build. Blueprint customizations can be applied on top by end-users that want to modify their deployments.

A quick example that sets up a very default partition layout (BIOS boot, ESP, XBOOTLDR, and root partition) before explanation and more complex examples.

> [!WARNING]
> *The BIOS boot partition is currently required by `bootupd`, hence we've included it here in every example. This might change in the future and be dependent on the container itself; see [this issue](https://github.com/coreos/bootupd/issues/1067).*

```yaml
mount_configuration: "units"
partition_table:
  type: "gpt"
  partitions:
    - size: "1 MiB"
      type: "21686148-6449-6e6F-744e-656564454649"
      bootable: true
    - size: "200 MiB"
      type: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
      payload_type: "filesystem"
      payload:
        type: "vfat"
        mountpoint: "/boot/efi"
        label: "ESP"
        fstab_options: "defaults,uid=0,gid=0,umask=077,shortname=winnt"
        fstab_freq: 0
        fstab_passno: 2
    - size: "2 GiB"
      type: "bc13c2ff-59e6-4262-a352-b275fd6f7172"
      payload_type: "filesystem"
      payload:
        type: "ext4"
        label: "boot"
        mountpoint: "/boot"
        fstab_options: "defaults"
        fstab_freq: 0
        fstab_passno: 0
    - size: "4 GiB"
      type: "44479540-f297-41b2-9af7-d131d5f0458a"
      payload_type: "filesystem"
      payload:
        type: "ext4"
        label: "root"
        mountpoint: "/"
        fstab_options: "defaults"
        fstab_freq: 0
        fstab_passno: 0
```

*The type UUIDs used in this example come from the [Discoverable Partitions Specification](https://uapi-group.org/specifications/specs/discoverable_partitions_specification/).*

`mount_configuration` is an enum and can hold the values `fstab`, `units`, or `none`. It dictates how the mountpoints are configured in the disk image. `fstab` will write an `/etc/fstab`, `units` will write systemd mount unit files, and `none` will do neither; leaving it up to tooling such as `systemd-gpt-auto-generator` to figure out what to mount where.

`rootfs_size_multiplier` is an *optional* non-negative, finite floating point number that overrides the minimum root filesystem size, normally twice the container image size (to leave room for an in-place update). The minimum becomes the container size multiplied by this value. `0` removes the container-based minimum entirely, leaving the root filesystem sized from the requested disk/partition size and other partitioning rules (such as `grow_root_to_fill_disk`) as usual.

Explicitly setting `rootfs_size_multiplier` (including to 2, the default value) also disables the hardcoded minimum directory sizes (1 GiB for `/`, 2 GiB for `/usr`) that `image-builder` otherwise enforces. Omitting the field keeps both the default multiplier and those minimums.

`partition_table` is an object with the following properties:

- `type`, an `enum` that can be `gpt` or `dos` and sets the partition table format to use.
- `partitions`, a list of objects each of which represents a partition.
- `size`, an *optional* string with units to set the overall disk size (e.g. `"10 GiB"`). If omitted the disk will be sized to fit all partitions.
- `policy`, an *optional* object containing partition table policy options:
  - `grow_root_to_fill_disk`, an *optional* boolean (defaults to `true`). When `true` (or omitted), the partition containing the root filesystem (`/`) is automatically grown to fill any remaining disk space. Set to `false` to keep the root partition at its specified size, leaving unallocated space on the disk. This is useful when the image is expected to be grown at first boot (e.g. via `cloud-utils-growpart`) or when you want a compact disk image.

Here's an example using `grow_root_to_fill_disk: false` to produce a 10 GiB disk where the root partition stays at 4 GiB, leaving the remaining space unallocated:

```yaml
mount_configuration: "units"
partition_table:
  type: "gpt"
  size: "10 GiB"
  policy:
    grow_root_to_fill_disk: false
  partitions:
    - size: "1 MiB"
      type: "21686148-6449-6e6F-744e-656564454649"
      bootable: true
    - size: "200 MiB"
      type: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
      payload_type: "filesystem"
      payload:
        type: "vfat"
        mountpoint: "/boot/efi"
        label: "ESP"
        fstab_options: "defaults,uid=0,gid=0,umask=077,shortname=winnt"
        fstab_freq: 0
        fstab_passno: 2
    - size: "4 GiB"
      type: "0fc63daf-8483-4772-8e79-3d69d8477de4"
      payload_type: "filesystem"
      payload:
        type: "ext4"
        label: "root"
        mountpoint: "/"
        fstab_options: "defaults"
        fstab_freq: 0
        fstab_passno: 0
```

#### Partitions

Each partition can have the following properties:

- `size`, a string with units to set the size of the partition.
- `type`, the partition type GPT UUID *or* DOS ID.

- `bootable`, an *optional* boolean indicating that this partition is legacy BIOS bootable (GPT) or active (DOS).
- `uuid`, an *optional* string containing the partition UUID itself. Should be omitted and will be based on a PRNG, fixing this value can lead to issues trying to mount the same disk multiple times.
- `label`, an *optional* `string` containing the partition name (**not** the filesystem label) for GPT.
- `attrs`, an *optional* array of unsigned integers that set partition attribute flags for GPT.

- `payload_type`, an `enum` that contains one `filesystem`, `luks`, `lvm`, `btrfs`, `raw`. This field dictates what goes into the `payload` object that comes next.
- `payload`, an object based on the value of `payload_type`. `payload_type`s and their `payload` contents are explained below.

##### Payloads

###### Filesystem

For a `payload_type: filesystem` the `payload` has the following properties:

- `type`
- `mountpoint`, a `string` that tells where this partition should be mounted.


- `label`, an *optional* `string` that contains the filesystem label.
- `fstab_options`
- `fstab_freq`
- `fstab_passno`
- `mkfs_options`, an *optional* object containing filesystem-specific mkfs options. Currently supported properties:
  - `verity`, an *optional* `boolean` to enable fs-verity (ext4 only).
  - `geometry`, an *optional* object for drive geometry (vfat only), with the following properties:
    - `heads`, an `integer` setting the number of heads.
    - `sectors_per_track`, an `integer` setting the number of sectors per track.
  - `agcount`, an *optional* `integer` setting the number of allocation groups (xfs only).

Here's an example defining a few partition with XFS filesystem(s):

```
mount_configuration: "units"
partition_table:
  type: "gpt"
  partitions:
    - size: "1 MiB"
      type: "21686148-6449-6e6F-744e-656564454649"
      bootable: true
    - size: "200 MiB"
      type: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
      payload_type: "filesystem"
      payload:
        type: "vfat"
        mountpoint: "/boot/efi"
        label: "ESP"
        fstab_options: "defaults,uid=0,gid=0,umask=077,shortname=winnt"
        fstab_freq: 0
        fstab_passno: 2
    - size: "2 GiB"
      type: "bc13c2ff-59e6-4262-a352-b275fd6f7172"
      payload_type: "filesystem"
      payload:
        type: "xfs"
        label: "boot"
        mountpoint: "/boot"
    - payload_type: "filesystem"
      payload:
        type: "xfs"
        label: "root"
        mountpoint: "/"
```

To pass custom mkfs options, use the `mkfs_options` field. For example, to set the XFS allocation group count:

```yaml
    - payload_type: "filesystem"
      payload:
        type: "xfs"
        label: "root"
        mountpoint: "/"
        mkfs_options:
          agcount: 4
```

Or to set custom drive geometry on a vfat partition:

```yaml
    - payload_type: "filesystem"
      payload:
        type: "vfat"
        mountpoint: "/boot/efi"
        label: "ESP"
        mkfs_options:
          geometry:
            heads: 64
            sectors_per_track: 32
```

###### LVM

> [!WARNING]
> *LVM configurations currently do not work with bootable containers in `image-builder`. See [here](https://github.com/osbuild/images/issues/2228).*

###### btrfs

For a `payload_type: btrfs` the `payload` has the following properties:

- `subvolumes`, a list of objects.

The `subvolumes` objects have the following properties:

- `name`
- `mountpoint`

An example of using the `btrfs` payload:

```yaml
mount_configuration: "units"
partition_table:
  type: "gpt"
  partitions:
    - size: "1 MiB"
      bootable: true
      type: "21686148-6449-6e6F-744e-656564454649"
    - size: "200 MiB"
      type: "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
      payload_type: "filesystem"
      payload:
        type: "vfat"
        mountpoint: "/boot/efi"
        label: "ESP"
        fstab_options: "defaults,uid=0,gid=0,umask=077,shortname=winnt"
        fstab_freq: 0
        fstab_passno: 2
    - size: "2 GiB"
      type: "bc13c2ff-59e6-4262-a352-b275fd6f7172"
      payload_type: "filesystem"
      payload:
        type: "ext4"
        label: "boot"
        mountpoint: "/boot"
        fstab_options: "defaults"
        fstab_freq: 0
        fstab_passno: 0
    - size: "4 GiB"
      type: "44479540-f297-41b2-9af7-d131d5f0458a"
      payload_type: "btrfs"
      payload:
        subvolumes:
          - name: "root"
            mountpoint: "/"
          - name: "home"
            mountpoint: "/home"
          - name: "var"
            mountpoint: "/var"
```

*To use `btrfs` your container must set its configured root filesystem to `btrfs`, or it must be passed when `image-builder` is called.*

*To use `btrfs` your build host and container kernel must support `btrfs`.*

###### LUKS

> [!WARNING]
> *LUKS configurations currently do not work with bootable containers in `image-builder`. See [here](https://github.com/osbuild/images/issues/2228).*

### `blueprint.json` / `blueprint.toml`

A container can provide a default blueprint at `/usr/lib/image-builder/bootc/blueprint.json` or `/usr/lib/image-builder/bootc/blueprint.toml`. When you omit `--blueprint`, `image-builder` uses the selected variant's blueprint if available and otherwise falls back to the container's default blueprint. The same validation rules and supported options apply as for an external blueprint.

Passing `--blueprint` replaces the entire embedded blueprint, including any disk or filesystem customizations. You can pass an empty TOML file or a JSON file containing `{}` to disable the embedded blueprint. Separate configuration files such as `disk.yaml` still apply.

Example `blueprint.json`:

```json
{
  "customizations": {
    "user": [
      {
        "name": "admin",
        "groups": ["wheel"]
      }
    ],
    "kernel": {
      "append": "quiet"
    }
  }
}
```

Equivalent `blueprint.toml`:

```toml
[[customizations.user]]
name = "admin"
groups = ["wheel"]

[customizations.kernel]
append = "quiet"
```

For backward compatibility, `config.json` and `config.toml` are also recognized at the same locations. The `blueprint.*` filenames take precedence when both exist.

Like `disk.yaml`, these files support [deployment variant](#deployment-variants) overrides.

### Deployment Variants

Containers can ship multiple `disk.yaml`, `iso.yaml`, `extras.yaml`, and/or `blueprint.json`/`blueprint.toml` configurations as *deployment variants*. Variants allow a single container image to produce different configurations depending on the target environment, for example a `secure-execution` variant with verity partitions for s390x, or `btrfs` vs `ext4` variants for Fedora images.

Variants are placed in the `variant.d/` subdirectory, with each variant in its own named directory:

```
/usr/lib/image-builder/bootc/
├── disk.yaml              # default configuration
├── iso.yaml               # default ISO configuration
├── extras.yaml            # default extras configuration
├── blueprint.json         # default blueprint customizations
└── variant.d/
    ├── btrfs/
    │   ├── disk.yaml      # btrfs partition layout
    │   └── extras.yaml    # btrfs-specific extras
    └── secure-execution/
        ├── disk.yaml      # s390x SE partition layout
        └── blueprint.json # s390x SE customizations
```

Each variant directory may contain a `disk.yaml`, `iso.yaml`, `extras.yaml`, and/or `blueprint.json`/`blueprint.toml`. When a variant is selected at build time with `--bootc-variant`, `image-builder` uses the variant's configuration files. For any file not provided by the variant, `image-builder` falls back to the default configuration.

Users can list available variants and select one at build time:

```console
$ image-builder bootc variants --ref quay.io/fedora/fedora-bootc:latest
btrfs
plain
$ sudo image-builder build --bootc-ref quay.io/fedora/fedora-bootc:latest --bootc-variant btrfs qcow2
# ...
```

Container publishers can use `$TARGETARCH` or other Containerfile logic to include different variants for different architectures.

### `iso.yaml`

A YAML file containing instructions for constructing an ISO. This YAML file is used for the `generic-iso` and `ostree-iso` image types which makes as few assumptions as possible and thus needs extra instructions to tell them what to do. Read [more about these iso images](./10-isos.md) to see what you can do with this file.

```yaml
label: "Fedora-bootc-Installer"
grub2:
  entries:
    - name: "Install Fedora (bootc)"
      linux: "/images/pxeboot/vmlinuz inst.stage2=hd:LABEL=Fedora-bootc-Installer console=tty0 inst.text selinux=0"
      initrd: "/images/pxeboot/initrd.img"
```

### `extras.yaml`

A YAML file that declares additional build artifacts ("extras") that `image-builder` can produce alongside the main disk image. Currently only partition extras are supported, which extract individual partitions from the built disk image as separate files.

The canonical location for this file is `/usr/lib/image-builder/bootc/extras.yaml`. Like `disk.yaml` and `iso.yaml`, this file supports [deployment variant](#deployment-variants) overrides via `variant.d/<name>/extras.yaml`.

```yaml
partitions:
  boot:
    mountpoint: /boot
    filename: boot.img
    compression: xz
  data:
    mountpoint: /var/data
```

`partitions` is a map where each key is the name of the extra and each value is an object with the following properties:

- `mountpoint`, a `string` identifying which partition to extract from the disk image. This must match a mountpoint defined in the partition table (either from `disk.yaml` or the base partition table). For mountpoints inside container types (Btrfs, LVM, LUKS, etc.) the entire enclosing partition is exported rather than just the individual mountpoint.
- `filename`, an *optional* `string` to override the output filename. If omitted, the file is named `<name>.raw` (or `<name>.raw.<ext>` when compressed).
- `compression`, an *optional* `string` specifying the compression format to apply to the extracted partition (e.g. `xz`, `zstd`).

Extras defined in this file are visible in `image-builder bootc inspect` output and can be included in a build with `--with-extra`:

```sh
image-builder build --type qcow2 --with-extra partition:boot ...
```
