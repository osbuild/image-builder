### Useful cmds

The following utilities, defined in the `cmd/` directory, are useful for
development and testing. They **should not** be relied on for production
purposes. In particular, command line options and default behavior can change
at any time.

The following are high level descriptions of what some of the utilities can do
and how they can be used during development. For specific flags and options,
refer to each command's help output and doc strings.

Each utility can be compiled using `go build -o <outputfile> ./cmd/<utility>`
or run directly using `go run ./cmd/<utility>`. Use `go run ./cmd/<utility>
-help` for option descriptions (e.g. `go run ./cmd/gen-manifests -help`).

#### Manifest generation

The `gen-manifests` tool can be used to generate all or a subset of the
manifests for the images defined in the repository. This is useful for quickly
seeing the effects of changes in image definitions on the manifest and the
image build itself. While manifests are meant to be machine readable, it is
often much faster to inspect the difference between two manifests (before and
after a change in code) to evaluate if a change is having the desired effect.

Manifests can be generated with or without content resolution (e.g. package
depsolving, containers, ostree commits). If you are working on changes in image
definitions that do not rely on content (e.g. an image type's partition table),
manifests without resolved content can be generated almost instantly. Note that
even though content is not resolved and packages are not depsolved, the
selected packages without their dependencies are still added to generated
manifests, so disabling package depsolving can also be used to inspect package
selection without dependencies.

Manifests should be generated with all content enabled if they are going to be
built. A common workflow when working on changing image definitions, or adding
a new image type, might be:
1. Generate the manifests for the image types that you will be working on.
2. Make changes in an existing image definition or add a new image type.
3. Add appropriate configuration changes:
    - If a new image type is added, add it to the [config
      list](test/config-list.json) under an appropriate configuration file or
      write a new one.
    - If an existing image type is being modified, and the change depends on an
      image customization, make sure the modification is covered by an existing
      [test config](test/configs).
4. Generate the relevant manifests without content (`-packages=false
   -containers=false -commits=false`).
    - If the change depends on a customization, it might be more useful to
      generate multiple manifests with different configuration options set and
      inspect the differences between them.
5. Inspect the differences between manifests generated in steps 1 and 4.
6. Generate manifest with all content enabled for the relevant image types.
7. Build at least one of the manifests using `osuild` and inspect the output
   (boot the image or mount it to look for the desired changes).

_NOTE: By default, manifests created with the `gen-manifest` tool contain extra
metadata. The manifest itself is stored under the key "manifest". You can
extract the actual manifest using `jq .manifest
<manifestfile>.json`. Alternatively, you can generate manifests without
metadata using the `-metadata=false` option._

#### Diffing manifests

When working on image definitions it is often useful to see the effect
this has on existing manifests. The tool `gen-manifests-diff` will generate
a diff against the osbuild manifests produced by the current upstream "main"
branch of the "images" library. If a first argument is passed the diff
is generated against the given revision or git tag of upstream.

Note that no content is resolved, just like in step 4 of [Manifest
generation](#manifest-generation) described above. This is done so that the
diff is small and fast. Because of this, the following should be noted:
- Repository changes are not caught. As long as the repository URLs and
  configurations are the same between runs, the same exact manifest is
  generated.
- Upstream packaging dependency changes will not be caught. Similar to the
  previous note, no changes in package versions or dependencies will occur if
  the repository URLs and configurations don't change.
- Functionality that depends on package inclusion or package versions might not
  behave as expected. This can have several side effects:
    - If a stage or stage option depends on a specific package being in the
      image and that package is only added as a dependency, the manifest will
      always be generated as if the package is not included. The alternative
      functionality will never be visible in a manifest, unless the package is
      added to an image type's package list explicitly or is selected in the
      blueprint.
    - If a stage or stage option depends on a specific package version, the
      manifest will always be generated with the same behaviour (depending on
      the mock package version generated for the unresolved manifest), so a
      change in this behaviour between manifests or between commits will never
      be visible.
- The same notes apply for containers and ostree commits. Remote changes in a
  container registry or ostree repository will never be visible in manifests
  with unresolved content unless the URLs and refs change.

#### Building images

You can build an image by generating its manifest and then running
osbuild. Alternatively, the `cmd/build` tool can perform both steps in one
call. It will generate a manifest, build the image, and store both the image
and its manifest in the output directory.

The build tool must be run as root because image building with osbuild requires
superuser privileges. It is **not recommended** to run `sudo go run
./cmd/build` however. The `go run` command can make changes to the go build
cache and if these changes are made as root, it can cause issues when running
other go commands in the future as a regular user. Instead, it is recommended
to first build the binary and then run it as root:
```
go build -o bin/build ./cmd/build
sudo ./bin/build ...
```

#### Booting images

You can boot an image in its target environment by using the appropriate
command from `cmd/`.

### AWS

For example, to boot an AMI or EC2 image, you can use the `./cmd/boot-aws`
command with the `setup` subcommand:
```bash
go run ./cmd/boot-aws setup \
     --region "${AWS_REGION}" \
     --ami "${AMI_ID}" \
     --instance-type "${INSTANCE_TYPE}" \
     --vpc-id "${VPC_ID}" \
     --subnet-id "${SUBNET_ID}" \
     --user-data "${PATH_TO_USER_DATA}" \
     --resourcefile ./aws-test-resources.json
```
where:
- `${AWS_REGION}` is the AWS region to use,
- `${AMI_ID}` is the ID of an existing AMI,
- `${INSTANCE_TYPE}` is the EC2 instance type to launch, for example
  `t3.small` for `x86_64` or `t4g.medium` for `aarch64`. It must match the
  architecture of the AMI being booted,
- `${VPC_ID}` and `${SUBNET_ID}` optionally select the VPC and subnet to use;
  if either option is specified, both are required,
- `${PATH_TO_USER_DATA}` points to a cloud-init user-data file. Its contents
  are passed to EC2 unchanged.

The `setup` subcommand launches one instance by default. Pass `--instances N`
to launch N instances from the same AMI, with the same instance type and user
data. Pass `--efa` to attach an EFA interface to each instance and allow
traffic among members of their security group. EFA requires an EFA-capable
instance type, `--vpc-id`, and `--subnet-id`.

AWS credentials are loaded from the default AWS credential chain. They can
instead be supplied explicitly with `--access-key-id`, `--secret-access-key`,
and optionally `--session-token`.

The command creates a security group configured to allow SSH access and
launches an instance from the AMI. It waits until the instance is ready and
prints its public IP address, falling back to its private IP address when no
public address is assigned. When using a private address, the host running the
command must have a route to the selected subnet so it can connect to the
instance over SSH.

The IDs of all created resources are stored in the file specified by the
`--resourcefile` flag. This can be used to tear down all the resources created
by the `setup` subcommand:
```bash
go run ./cmd/boot-aws teardown \
     --resourcefile ./aws-test-resources.json
```

Alternatively, a setup-test-teardown procedure can be run in a single command using the `run` subcommand:
```bash
go run ./cmd/boot-aws run \
     --region "${AWS_REGION}" \
     --ami "${AMI_ID}" \
     --instance-type "${INSTANCE_TYPE}" \
     --username "${USERNAME}" \
     --ssh-privkey "${PATH_TO_SSH_PRIVATE_KEY}" \
     --vpc-id "${VPC_ID}" \
     --subnet-id "${SUBNET_ID}" \
     --user-data "${PATH_TO_USER_DATA}" \
     ${PATH_TO_EXECUTABLE}
```

This performs the same steps as the `setup` subcommand, uploads the specified
executable to the instance, runs it, and then performs the same actions as the
`teardown` subcommand. The user-data must configure `${USERNAME}` with an SSH
key matching `${PATH_TO_SSH_PRIVATE_KEY}`.

### OCI

To boot a custom image on Oracle Cloud Infrastructure, use `./cmd/boot-oci`
with the `setup` subcommand:
```bash
go run ./cmd/boot-oci setup \
  --region "${OCI_REGION}" \
  --compartment-id "${COMPARTMENT_ID}" \
  --subnet-id "${SUBNET_ID}" \
  --availability-domain "${AVAILABILITY_DOMAIN}" \
  --image "${IMAGE_OCID}" \
  --arch "${IMAGE_ARCHITECTURE}" \
  --ssh-authorized-keys-file "${PATH_TO_SSH_PUBLIC_KEY}" \
  --user-data ./user-data.yaml \
  -r "${TMP_RESOURCE_FILE}"
```
where:
- `${OCI_REGION}` is the OCI region (must match the image and subnet),
- `${COMPARTMENT_ID}` is the compartment for the instance (must match the subnet),
- `${SUBNET_ID}` is a subnet that allows public IPs for SSH,
- `${AVAILABILITY_DOMAIN}` is the availability domain for the instance (for
  example `gzqB:US-CHICAGO-1-AD-1`; required for regional subnets),
- `${IMAGE_OCID}` is the OCID of an existing custom image,
- `${IMAGE_ARCHITECTURE}` is `x86_64` or `aarch64`,
- `${PATH_TO_SSH_PUBLIC_KEY}` is an SSH public key file (same as `oci` CLI
  `--ssh-authorized-keys-file`),
- `${TMP_RESOURCE_FILE}` stores `region`, `instance`, and `public-ip` (for
  example `/tmp/oci-boot.json`).

OCI credentials are read from `~/.oci/config`.

For example, create `user-data.yaml` with an SSH user:

```yaml
#cloud-config
users:
  - name: example-user
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    shell: /bin/bash
    ssh_authorized_keys:
      - ssh-ed25519 AAAA... replace-with-your-public-key
```

The command launches an instance, waits until it is running, and prints its
public IP. Optional `--shape` and `--shape-config` override the default flex
shape for the architecture. Pass `--debug` to print launch parameters.

Resource IDs are written to `--resourcefile` / `-r`. Tear down with:
```bash
go run ./cmd/boot-oci teardown -r "${TMP_RESOURCE_FILE}"
```
The region is taken from the resources file; do not pass `--region` to
`teardown`.

Alternatively, a setup-test-teardown procedure can be run in a single command
using the `run` subcommand:
```bash
go build -o check-host-config-x86_64 ./cmd/check-host-config

go run ./cmd/boot-oci run \
  --region "${OCI_REGION}" \
  --compartment-id "${COMPARTMENT_ID}" \
  --subnet-id "${SUBNET_ID}" \
  --availability-domain "${AVAILABILITY_DOMAIN}" \
  --image "${IMAGE_OCID}" \
  --arch "${IMAGE_ARCHITECTURE}" \
  --username opc \
  --ssh-privkey "${PATH_TO_SSH_PRIVATE_KEY}" \
  --ssh-authorized-keys-file "${PATH_TO_SSH_PUBLIC_KEY}" \
  --user-data ./user-data.yaml \
  ./check-host-config-x86_64 ./test/configs/empty.json
```

This calls the same launch path as `setup`, SSHs into the instance using
`${PATH_TO_SSH_PRIVATE_KEY}`, uploads the executable and its arguments, runs
them, and then terminates the instance. `${PATH_TO_SSH_PUBLIC_KEY}` is sent
to OCI at launch. User-data is base64-encoded as required by OCI and passed in
the `user_data` metadata field; the private key never leaves the host running
`boot-oci`.

### GCP

To boot a custom image on Google Compute Engine, use `./cmd/boot-gcp` with the
`setup` subcommand:
```bash
go run ./cmd/boot-gcp setup \
  --project "${GCP_PROJECT}" \
  --zone "${GCP_ZONE}" \
  --subnet "${GCP_SUBNET}" \
  --image "${IMAGE_NAME}" \
  --arch "${IMAGE_ARCHITECTURE}" \
  --username osbuild \
  --ssh-pubkey "${PATH_TO_SSH_PUBLIC_KEY}" \
  -r "${TMP_RESOURCE_FILE}"
```
where `${IMAGE_NAME}` is the image name in the project (not a file path).
Credentials use Application Default Credentials or `--credentials` for a
service account JSON file.

The user is provisioned by a startup script, which requires the Google guest
agent in the image. For images that use cloud-init instead (for example
`gce-3p`), pass a cloud-init user-data file with `--user-data`:
```bash
go run ./cmd/boot-gcp setup \
  --project "${GCP_PROJECT}" \
  --zone "${GCP_ZONE}" \
  --subnet "${GCP_SUBNET}" \
  --image "${IMAGE_NAME}" \
  --arch "${IMAGE_ARCHITECTURE}" \
  --username osbuild \
  --ssh-pubkey "${PATH_TO_SSH_PUBLIC_KEY}" \
  --user-data "${PATH_TO_USER_DATA}" \
  -r "${TMP_RESOURCE_FILE}"
```
The contents of `${PATH_TO_USER_DATA}` are set as the instance's `user-data`
metadata unchanged, and must configure the user with an SSH key, for example:
```yaml
#cloud-config
users:
  - name: osbuild
    sudo: "ALL=(ALL) NOPASSWD:ALL"
    ssh_authorized_keys:
      - ssh-rsa AAAA...
```

Resource IDs are written to `--resourcefile` / `-r`. Tear down with:
```bash
go run ./cmd/boot-gcp teardown -r "${TMP_RESOURCE_FILE}"
```

Alternatively, use the `run` subcommand to boot, upload and run
`check-host-config`, then tear down (same flags as `setup`, plus
`--ssh-privkey`).

#### Listing available image type configurations

The `cmd/list-images` utility simply lists all available combinations of
distribution, architecture, and image type. It also supports filtering one or
more of those three variables.
