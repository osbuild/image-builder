# image-builder CLI

Build images from the command line in a convenient way.

## Run via container

```console
$ sudo podman run --privileged \
   -v ./output:/output \
   ghcr.io/osbuild/image-builder-cli:latest \
   build \
   --distro fedora-45 \
   minimal-raw
```

## Installation

You can install `image-builder` in Fedora and CentOS from the repositories:

```console
$ dnf install image-builder
```

As this project is under development right now we provide up-to-date
development snapshots of the main branch through COPR:

```console
$ dnf copr enable @osbuild/osbuild
$ dnf copr enable @osbuild/image-builder
$ dnf install image-builder
```

On RHEL systems, pass the platform argument:

```console
$ dnf copr enable @osbuild/osbuild rhel-10-x86_64
$ dnf copr enable @osbuild/image-builder rhel-10-x86_64
$ dnf install image-builder
```

You can also install `image-builder` via the go build system.

```console
$ go run github.com/osbuild/image-builder/cmd/image-builder@main
```
or install it into `$GOPATH/bin`
```console
$ go install github.com/osbuild/image-builder/cmd/image-builder@main
```

Lastly you can use a container:

```console
$ sudo podman run --privileged ghcr.io/osbuild/image-builder-cli
```

When building an image in the container it will be written to `/output` in the container. If you want the produced images available on your host system mount that directory:

```console
$ mkdir output
$ sudo podman run --privileged -v ./output:/output ghcr.io/osbuild/image-builder-cli
```

## Compilation

You can compile the application in `cmd/image-builder` with
the normal `go` command or use

```console
$ make build
```

## Prerequisites

Make sure to have the required `osbuild` RPMs installed:
```console
$ sudo dnf install osbuild osbuild-depsolve-dnf
```

Check if there is enough space in /tmp, as some larger image configurations may
need to create larger temporary files. For technical reasons (SELinux), the
image builder cannot be configured to use a directory other than /tmp; in this
case, enabling (or increasing) swap space will do the trick.

## Examples

### Listing

To see the list of buildable images run:
```console
$ image-builder list
...
centos-9 type:qcow2 arch:x86_64
...
rhel-10.0 type:ami arch:x86_64
...
```

### Building

To actually build an image run:
```console
$ sudo image-builder build qcow2 --distro centos-9
...
```
this will create a directory `centos-9-qcow2-x86_64` under which the
output is stored.

With the `--with-manifest` option an
[osbuild](https://github.com/osbuild/osbuild) manifest will be
placed in the output directory too.

With the `--with-sbom` option an SPDX SBOM document will be
placed in the output directory too.

### Blueprints

Blueprints are supported, first create a `config.toml` and put e.g.
the following content in:
```toml
[[customizations.user]]
name = "alice"
password = "bob"
key = "ssh-rsa AAA ... user@email.com"
groups = ["wheel"]
```
Note that both toml and json are supported for the blueprint format.

See https://osbuild.org/docs/user-guide/blueprint-reference/ for
the full blueprint reference.

Then just pass them as an additional argument after the image type:
```console
$ sudo image-builder build qcow2 --blueprint ./config.toml --distro centos-9
...
```

### Adding registrations

Adding registrations/subscriptions to an image can be done at
build time via the `--registrations` command line option. When
using this option the resulting image will include the given
subscriptions/registrations in the resulting image.

Currently the Red Hat subscription is supported, e.g.
```console
$ cat > registrations.json <<EOF
{
  "redhat": {
    "subscription": {
      "activation_key": "replace-with_activation_key",
      "organization": "replace-with_org",
      "server_url": "replace-with_server_url",
      "base_url": "replace_with-base_url",
      "insights": true,
      "rhc": true,
      "proxy": "replace-with_proxy"
    }
  }
}
EOF
$ sudo image-builder build qcow2 --registrations registrations.json --distro centos-9
```
Note that some of these options are optional and the image must have
`subscription-manager` installed.

### Cross architecture building

When `qemu-user-static` is installed images can be build for foreign
architectures. To do this, pass `--arch`, e.g.:

```console
$ sudo image-builder build --arch=riscv64 minimal-raw --distro fedora-45
```
building is about 8x-10x slower than native building but still fast
enough to be usable.

Note that this feature is considered experimental currently.


### SBOMs

It is possible to generate spdx based SBOM (software bill of materials)
documents as part of the build. Just pass `--with-sbom` and
it will put them into the output directory.

### Cloud integration

When building an image type that can be uploaded to the cloud
(e.g. an "ami") image-builder will automatically upload if
all cloud parameters are provided, e.g.
```
$ image-builder build ami --distro centos-9 \
    --aws-region us-east-1 \
	--aws-bucket example-bucket \
	--aws-ami-name my-image-1
```
Images can also be uploaded with the `image-builder upload` command
after they are built.

For example, upload and register an OCI custom image using credentials from
the standard OCI configuration:

```console
$ image-builder upload --to=oci \
    --oci-bucket example-bucket \
    --oci-namespace example-namespace \
    --oci-compartment-id ocid1.compartment.oc1..example \
    --oci-image-name my-image \
    image.qcow2
```



### Filtering

When listing images, it is possible to filter:
```console
$ image-builder list --filter ami
...
centos-9 type:ami arch:x86_64
...
rhel-8.5 type:ami arch:aarch64
...
rhel-10.0 type:ami arch:aarch64
```
or be more specific
```console
$ image-builder list --filter "arch:x86*" --filter "distro:*centos*"
centos-9 type:ami arch:x86_64
...
centos-9 type:qcow2 arch:x86_64
...
```

The following filters are currently supported, shell-style globbing is supported:
 * distro: the distro name (e.g. fedora-45)
 * arch: the architecture name (e.g. x86_64)
 * type: the image type name (e.g. qcow2)
 * bootmode: the bootmode (legacy, UEFI, hybrid)

### Text control

The text format can also be switched, supported are "text", "json":
```console
$ image-builder list --format=json
[
  {
    "distro": {
      "name": "centos-9"
    },
    "arch": {
      "name": "aarch64"
    },
    "image_type": {
      "name": "ami"
    }
  },
...
  {
    "distro": {
      "name": "rhel-10.0"
    },
    "arch": {
      "name": "x86_64"
    },
    "image_type": {
      "name": "wsl"
    }
  }
]
```

### Version information

To show version information about the installed `image-builder`:
```console
$ image-builder version
image-builder:
  version: 0.5
  commit: abc123
  dependencies:
    images: v0.100.0
    osbuild: "105"
```

The output format can be changed with `--format`, supported formats are `yaml` (default) and `json`:
```console
$ image-builder version --format=json | jq '.["image-builder"].version'
"0.5"
```

## Modifying the set of used repositories

There are various ways to add extra repositories or override the default
base repositories. Most users will want to use the
[blueprint systems](https://osbuild.org/docs/user-guide/blueprint-reference/#repositories)
for this. Repositories that are part of the blueprint will get added
to the installed image but are not used at build time to install third-party
packages.

To change repositories during image build time the command line options
`--force-repo-dir`, `--extra-repo` and `--force-repo` can be used. The
repositories there will only be added during build time and will not be
available in the installed system (use the above blueprint options if that
is the goal). `--force-data-dir` and `--data-dir` are deprecated aliases for
`--force-repo-dir`.

Note that these options are targeting advanced users/use-cases and when
used wrongly can result in failing image builds or non-booting
systems.

## Using the force-repo-dir switch

When using the `--force-repo-dir` flag `image-builder` will look directly
inside `<repodir>` for a file called `<distro>.yaml` that contains the
repositories for the `<distro>`. JSON files (`<distro>.json`) still work.

This file is a simple architecture → repositories mapping that looks like
[this example](./data/repositories/centos-10.json).

### Adding extra repositories during the build

To add one or more extra repositories during the build use
`--extra-repo <baseurl>`, e.g. `--extra-repo file:///path/to/repo`.
This will make the content of the repository available during image
building and the dependency solver will pick packages from there as
appropriate (e.g. if that repository contains a libc or kernel with a
higher version number it will be picked over the default
repositories).

### Overriding the default base repositories during build

To completely replace the default base repositories during a build the
option `--force-repo=file:///path/to/repos` can be used.

When replacing repositories with Katello/Satellite kickstart trees, the host
system must be subscribed in order to access repositories. Unsubscribed hosts
can still access kickstart repositories published over HTTP. Keep in mind that
GPG check is disabled when overriding base repositories with `--force-repo`.
To use GPG, use `--force-repo-dir` with repository definition files instead.

Note that the repositories defined there will be used for all
dependency solving and there is no safeguards, i.e. one can point to
a fedora-45 repository url and try to build a centos-9 image type and
the system will happily try its best (and most likely fail). Use with
caution.

### Using dnf repository configuration files

You can use `--force-repo` and `--extra-repo` with a dnf repo config file by
using the `dnf:` scheme like this:
  `--force-repo=dnf:///usr/share/dnf5/repos.d/fedora.repo`

This uses the following fields from the repo file for depsolving:
name, baseurl, metalink, mirrorlist, enable, gpgcheck, gpgkey, repo_gpgcheck

The configuration urls support dnf variable substitution via osbuild's
depsolver in osbuild release v200 and later.

## Subscriptions

When executing `image-builder` via `podman`, subscription information is
passed to the container and used to access Red Hat CDN. As long as the host
machine is properly subscribed with attached Red Hat Enterprise Linux
subscription, building RHEL images will work automatically.

To use content from Red Hat Satellite, follow the extra repositories section
above.

## FAQ

### Does this require a backend?

The `osbuild` binary is used to actually build the images but beyond that
no setup is required, i.e. no daemons like osbuild-composer.

### Can I have custom repository files?

Yes. Repositories are encoded as YAML in `<distro>.yaml` files (JSON
still works), for example `fedora-45.yaml`. See these
[examples](./data/repositories). Use `--force-repo-dir` and place the
files directly in that directory. For example, with
`--force-repo-dir ~/my-project --distro foo-1` the file must be at
`~/my-project/foo-1.yaml`.

### I get "Warnings during manifest creation" and the build stops, what can I do?

This is a safety feature so that in e.g. CI systems warnings cannot
go unnoticed. Add `--ignore-warnings` to the build if the warnings are
harmless.

## Project

 * **Website**: <https://www.osbuild.org>
 * **Bug Tracker**: <https://github.com/osbuild/image-builder/issues>
 * **Discussions**: <https://github.com/orgs/osbuild/discussions>
 * **Matrix (chat)**: [Image Builder channel on Fedora Chat](https://matrix.to/#/#image-builder:fedoraproject.org?web-instance[element.io]=chat.fedoraproject.org)
 * **Changelog**: <https://github.com/osbuild/image-builder/releases>

### Repository

 - **web**:   <https://github.com/osbuild/image-builder>
 - **https**: `https://github.com/osbuild/image-builder.git`
 - **ssh**:   `git@github.com:osbuild/image-builder.git`
