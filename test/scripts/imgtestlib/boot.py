import contextlib
import json
import os
import pathlib
import random
import re
import shutil
import signal
import string
import subprocess
import textwrap
import uuid
from tempfile import TemporaryDirectory
from typing import Dict, Generator, Optional

from .build import read_build_info, write_build_info
from .core import can_boot_test, find_image_file, read_manifest
from .gitlab import log_section
from .run import runcmd, runcmd_nc
from .vm import QEMU, get_free_port, use_ovmf_variants

BASE_TEST_EXEC = "check-host-config-"  # + arch
WSL_TEST_SCRIPT = "test/scripts/wsl-entrypoint.bat"
INITRAMFS_BOOT_TIMEOUT = 120
# We need up to 15 minutes for full Anaconda ISO installations
# But in some cases the CI systems are even slower, so use 1800s
ISO_BOOT_TIMEOUT = 1800


def ensure_env_vars(env_vars: Dict[str, Optional[str]]):
    missing = [name for name, value in env_vars.items() if value is None or value == ""]
    if missing:
        raise RuntimeError(f"Missing or empty environment variables: {missing}")


def get_aws_config():
    env_vars = {
        "key_id": os.environ.get("AWS_ACCESS_KEY_ID"),
        "secret_key": os.environ.get("AWS_SECRET_ACCESS_KEY"),
        "bucket": os.environ.get("AWS_BUCKET"),
        "region": os.environ.get("AWS_REGION")
    }
    ensure_env_vars(env_vars)
    return env_vars


def get_azure_config():
    env_vars = {
        "subscription": os.environ.get("AZURE_SUBSCRIPTION"),
        "tenant": os.environ.get("AZURE_TENANT"),
        "client_id": os.environ.get("AZURE_CLIENT_ID"),
        "client_secret": os.environ.get("AZURE_CLIENT_SECRET"),
        "resource_group": os.environ.get("AZURE_RESOURCE_GROUP"),
    }
    ensure_env_vars(env_vars)
    return env_vars


def get_gcp_config():
    env_vars = {
        "project": os.environ.get("GCP_PROJECT"),
        "bucket": os.environ.get("GCP_BUCKET"),
        "region": os.environ.get("GCP_REGION"),
    }
    ensure_env_vars(env_vars)
    env_vars["zone"] = os.environ.get("GCP_ZONE")
    env_vars["subnet"] = os.environ.get("GCP_SUBNET")
    return env_vars


def gcp_os_family(distro):
    """Map distro name to osbuild-upload-gcp --os-family for guest OS features."""
    if distro.startswith("rhel-8") or distro.startswith("centos-8"):
        return "rhel-8"
    if distro.startswith("rhel-10") or distro.startswith("centos-10"):
        return "rhel-10"
    if distro.startswith("fedora"):
        return "fedora"
    return "rhel-9"


def gcp_image_name(distro):
    # GCE image names only accept lowercase letters, digits, and hyphens.
    name = re.sub(r"[^a-z0-9-]", "-", distro.lower())
    return f"{name}-{uuid.uuid4()}"


def gcp_upload_object_name():
    # GCE only imports image archives whose object names end in .tar.gz.
    return f"osbuild-upload-{uuid.uuid4()}.tar.gz"


def get_wsl_config():
    azure_config = get_azure_config()
    env_vars = {
        "windows_snapshot": os.environ.get("AZURE_WINDOWS_SNAPSHOT"),
        "windows_ssh_privkey": os.environ.get("AZURE_WINDOWS_SSH_PRIVKEY"),
    }
    ensure_env_vars(env_vars)
    env_vars.update(azure_config)
    return env_vars


def get_oci_config():
    # Individual CI variables provide API authentication and upload targets.
    env_vars = {
        "region": os.environ.get("OCI_REGION"),
        "compartment_id": os.environ.get("OCI_COMPARTMENT_ID"),
        "subnet_id": os.environ.get("OCI_SUBNET_ID"),
        "bucket_name": os.environ.get("OCI_BUCKET_NAME"),
        "bucket_namespace": os.environ.get("OCI_BUCKET_NAMESPACE"),
        "private_key_path": os.environ.get("OCI_PRIVATE_KEY"),
        "user_id": os.environ.get("OCI_USER_ID"),
        "tenancy": os.environ.get("OCI_TENANCY"),
        "fingerprint": os.environ.get("OCI_FINGERPRINT"),
    }
    ensure_env_vars(env_vars)
    return env_vars


@contextlib.contextmanager
def oci_cli_config(oci_config) -> Generator[str, None, None]:
    # Temp config file for the boot-oci SDK client.
    with TemporaryDirectory() as tmpdir:
        config_path = os.path.join(tmpdir, "config")
        lines = [
            "[DEFAULT]",
            f"user={oci_config['user_id']}",
            f"fingerprint={oci_config['fingerprint']}",
            f"key_file={oci_config['private_key_path']}",
            f"tenancy={oci_config['tenancy']}",
            f"region={oci_config['region']}",
            "",
        ]
        with open(config_path, "w", encoding="utf-8") as config_fp:
            config_fp.write("\n".join(lines))
        yield config_path


@contextlib.contextmanager
def create_ssh_key(privkey_file=None, key_type=None):
    with TemporaryDirectory() as tmpdir:
        keypath = os.path.join(tmpdir, "testkey")
        ci_priv_key = os.environ.get("CI_PRIV_SSH_KEY")
        if privkey_file is not None:
            shutil.copyfile(privkey_file, keypath)
            os.chmod(keypath, 0o600)

            cmd = ["ssh-keygen", "-y", "-f", keypath]
            out, _ = runcmd(cmd)
            pubkey = out.decode()
            with open(keypath + ".pub", "w", encoding="utf-8") as pubkeyfile:
                pubkeyfile.write(pubkey)
        elif not key_type and ci_priv_key:
            # running in CI: use key from env
            with open(keypath, "w", encoding="utf-8") as keyfile:
                keyfile.write(ci_priv_key + "\n")
            os.chmod(keypath, 0o600)

            # get public key from priv key and write it out
            cmd = ["ssh-keygen", "-y", "-f", keypath]
            out, _ = runcmd(cmd)
            pubkey = out.decode()
            with open(keypath + ".pub", "w", encoding="utf-8") as pubkeyfile:
                pubkeyfile.write(pubkey)
        elif key_type == "rsa":
            cmd = ["ssh-keygen", "-t", "rsa", "-b", "2048", "-m", "pem", "-N", "", "-f", keypath]
            runcmd_nc(cmd)
        else:
            # create an ssh key pair with empty password
            cmd = ["ssh-keygen", "-t", "ecdsa", "-b", "256", "-m", "pem", "-N", "", "-f", keypath]
            runcmd_nc(cmd)

        yield keypath, keypath + ".pub"


@contextlib.contextmanager
def ensure_uncompressed(filepath):
    """
    If the file at the given path is compressed, decompress it and return the new file path.
    """
    base, ext = os.path.splitext(filepath)
    if ext == ".xz":
        print(f"Uncompressing {filepath}")
        # needs to run as root to set perms and ownership on uncompressed file
        runcmd_nc(["sudo", "unxz", "--verbose", "--keep", filepath])
        yield base
        # cleanup when done so the uncompressed file doesn't get uploaded to the build cache
        os.unlink(base)

    else:
        # we only do xz for now so it must be raw: return as is and hope for the best
        yield filepath


def write_cloud_init_user_data(pubkey_path, directory):
    ssh_key = pathlib.Path(pubkey_path).read_text(encoding="utf8").strip()
    user_data = pathlib.Path(directory) / "user-data.yaml"
    user_data_content = textwrap.dedent(f"""\
    #cloud-config
    users:
      - name: root
        ssh_authorized_keys:
          - {ssh_key}
      - name: osbuild
        groups: [wheel]
        sudo: ALL=(ALL) NOPASSWD:ALL
        ssh_authorized_keys:
          - {ssh_key}
    """)
    user_data.write_text(user_data_content, encoding="utf8")
    return user_data


@contextlib.contextmanager
def make_cloud_init(pubkey_path) -> Generator:
    with TemporaryDirectory() as tmpdir:
        user_data = write_cloud_init_user_data(pubkey_path, tmpdir)
        meta_data = pathlib.Path(tmpdir) / "meta-data"
        meta_data.write_text('{"instance-id": "i-1234567890abcdef0"}')
        cloud_init = pathlib.Path(tmpdir) / "cloud-init.img"
        ci_path = os.fspath(cloud_init)

        # Create cloud-init image with a FAT filesystem for maximum compatibility.
        # The RHIVOS images need this.
        subprocess.check_call(["truncate", "--size", "64M", ci_path])
        subprocess.check_call(["mkfs.vfat", "-F", "32", "-n", "CIDATA", ci_path])
        subprocess.check_call(["mcopy", "-i", ci_path, os.fspath(meta_data), "::meta-data"])
        subprocess.check_call(["mcopy", "-i", ci_path, os.fspath(user_data), "::user-data"])
        yield ci_path


def arch_to_goarch(arch):
    """
    Convert architecture string to GOARCH format.
    """
    mapping = {
        "x86_64": "amd64",
        "aarch64": "arm64",
    }
    goarch = mapping.get(arch.lower())
    if goarch is None:
        return arch
    return goarch


def aws_instance_type(arch):
    """
    Return the EC2 instance type to boot test images of the given architecture on.
    """
    mapping = {
        "x86_64": "t3.small",
        "aarch64": "t4g.medium",
    }
    instance_type = mapping.get(arch.lower())
    if instance_type is None:
        raise RuntimeError(f"no EC2 instance type configured for architecture {arch!r}")
    return instance_type


def make_check_host_config(arch):
    goarch = arch_to_goarch(arch)
    # build without CGO so no dependencies are needed
    cmd = ["go", "build", "-o", "check-host-config-" + arch,
           "./cmd/check-host-config"]
    runcmd_nc(
        cmd,
        extra_env={
            "GOARCH": goarch,
            "CGO_ENABLED": "0",
        },
    )


class CannotRunQemuTest(Exception):
    def __init__(self, skip_reason):
        super().__init__(skip_reason)
        self.skip_reason = skip_reason


class MissingBootImplementation(Exception):
    def __init__(self, skip_reason):
        super().__init__(skip_reason)
        self.skip_reason = skip_reason


def qemu_cmd_scp_and_run(vm, cmd, privkey_path):
    # This is similar to what the other runners are doing but
    # it would be nice to find a better way, e.g. create a
    # bundle or compsoe a single script with the config
    # build-in/appended
    for arg in cmd:
        if os.path.exists(arg):
            vm.scp(arg, "/tmp/", user="osbuild", keyfile=privkey_path)
    vmcmd = ["/tmp/" + os.path.basename(arg) for arg in cmd]
    vmcmd = ["sudo", "-n", "--"] + vmcmd
    return vm.run(vmcmd, user="osbuild", keyfile=privkey_path)


def check_uki_boot(vm, privkey_path):
    def run(*args):
        return vm.run(args, user="osbuild", keyfile=privkey_path).stdout.strip()

    status = run("sudo", "-n", "bootctl", "--no-pager", "status")
    if not re.search(r"^\s*Product:\s+systemd-boot(?:\s|$)", status, re.MULTILINE):
        raise RuntimeError("The guest did not boot through systemd-boot")

    kernel_release = run("uname", "-r")
    uki = pathlib.PurePosixPath(run("sudo", "-n", "bootctl", "--print-stub-path"))
    if not str(uki.parent).lower().endswith("/efi/linux") or not uki.name.endswith(f"-{kernel_release}.efi"):
        raise RuntimeError(f"Booted kernel {kernel_release} did not come from the expected Type #2 UKI: {uki}")

    root_uuid = run("findmnt", "--noheadings", "--output", "UUID", "/")
    cmdline = run("cat", "/proc/cmdline").split()
    if not root_uuid or f"root=UUID={root_uuid}" not in cmdline:
        raise RuntimeError(f"The mounted root UUID {root_uuid!r} does not match the kernel command line")

    run("test", "-d", f"/usr/lib/modules/{kernel_release}/kernel")


def boot_qemu(arch, image_path, config_file, keep_booted=False, *, uki=False):
    cmd = [BASE_TEST_EXEC+arch, config_file]
    make_check_host_config(arch)
    with contextlib.ExitStack() as cm:
        uncompressed_image_path = cm.enter_context(ensure_uncompressed(image_path))
        (privkey_path, pubkey_path) = cm.enter_context(create_ssh_key())
        cloud_init = cm.enter_context(make_cloud_init(pubkey_path))
        cloud_init_args = ["-drive", f"file={cloud_init},if=virtio,format=raw,readonly=on"]
        with QEMU(uncompressed_image_path, arch=arch, extra_args=cloud_init_args) as vm:
            try:
                if uki:
                    vm.start(use_ovmf=True)
                    check_uki_boot(vm, privkey_path)
                qemu_cmd_scp_and_run(vm, cmd, privkey_path)
            finally:
                if keep_booted:
                    print("***********************************")
                    print(f"keeping the image {image_path} booted as requested, press enter or ctrl-c to stop")
                    print("to connect run:")
                    print(
                        f"ssh -i {privkey_path} -p {vm.ssh_port} -o UserKnownHostsFile=/dev/null "
                        "-o StrictHostKeyChecking=no osbuild@localhost")
                    signal.pause()


# pylint: disable=too-many-arguments,too-many-positional-arguments
def boot_qemu_iso_no_unattended_support(distro, arch, image_type, installer_iso_path, config_file,
                                        iso_embedded_ks_path=None):
    """
    Boot an ISO that has no "unattended" support in its blueprint.
    Manually create a custom kickstart file and modify the ISO to use it.
    """
    # If an embedded kickstart was provided, prepend its content to preserve original directives
    # (unless overridden by the unattended automation directives added below).
    custom_ks_content = None
    if iso_embedded_ks_path:
        with open(iso_embedded_ks_path, "r", encoding="utf-8") as fp:
            custom_ks_content = fp.read()
        print(f"ISO embedded kickstart content: \n{custom_ks_content}\n\n")

    rootpw = "".join(random.choices(string.ascii_uppercase + string.digits, k=18))
    rhsm = ""
    rhsm_unregister = ""

    # NOTE: we do not need to register the bootc image, since all content comes from the container
    if distro.startswith("rhel") and not image_type.startswith("bootc-"):
        org_id = os.getenv("SUBSCRIPTION_ORG")
        activation_key = os.getenv("SUBSCRIPTION_ACTIVATION_KEY")
        if not org_id or not activation_key:
            raise CannotRunQemuTest("rhel unattended tests need SUBSCRIPTION_ORG and SUBSCRIPTION_ACTIVATION_KEY env")
        rhsm = f'rhsm --organization="{org_id}" --activation-key="{activation_key}"'
        rhsm_unregister = textwrap.dedent("""\
        # ensure we unregister after the install again, no need to keep the system registered
        # and show up in the inventory
        subscription-manager unregister
        """)

    with contextlib.ExitStack() as cm:
        tmpdir = cm.enter_context(TemporaryDirectory(dir="/var/tmp"))
        (privkey_path, pubkey_path) = cm.enter_context(create_ssh_key())
        pubkey = pathlib.Path(pubkey_path).read_text("utf8").strip()
        unattended_ks = pathlib.Path(tmpdir) / "ks.cfg"

        ks_content = ""
        if custom_ks_content:
            ks_content += "# Content of the original ks embedded in the ISO\n"
            ks_content += custom_ks_content + "\n\n"

        ks_content += textwrap.dedent(f"""\
        # Unattended automation directives generated by boot_qemu_iso_no_unattended_support()
        text --non-interactive
        zerombr
        clearpart --all --initlabel
        autopart --type=plain
        network --activate --onboot=on
        reboot --eject
        user --name=osbuild --group=wheel --shell=/bin/bash
        sshkey --username=osbuild "{pubkey}"
        rootpw {rootpw}
        {rhsm}
        eula --agree
        # better debug for the sshd failure
        bootloader --append="console=ttyS0 systemd.journald.forward_to_console=1"
        %post
        # workaround for centos-10 as it fails to start here and that causes issue
        # with our "check-host-config.sh" that expects a non-degraded boot
        systemctl mask mcelog.service || true
        echo "osbuild ALL=(ALL) NOPASSWD:ALL" > /etc/sudoers.d/osbuild
        chmod 0440 /etc/sudoers.d/osbuild
        {rhsm_unregister}
        %end
        """)
        unattended_ks.write_text(ks_content)

        new_installer_iso_path = pathlib.Path(tmpdir) / os.path.basename(installer_iso_path)
        subprocess.check_call(
            ["sudo", "mkksiso",
             # Note that we could add:
             #    systemd.journald.forward_to_console=1
             # here as well but it produces extrem amounts of logs
             # that exceeds the gitlab limit
             "-c", "console=ttyS0",
             "--ks", os.fspath(unattended_ks),
             os.fspath(installer_iso_path), new_installer_iso_path])
        return _boot_qemu_iso(arch, new_installer_iso_path, config_file, privkey_path)


def boot_qemu_iso(arch, installer_iso_path, config_file):
    # We can only test the unattended-iso as the other configs require
    # interactive setup of the installer which we do not support in this
    # test-runner.
    with contextlib.ExitStack() as cm:
        # The "unattended-iso" has the CI ssh key, so if we are running
        # in CI we can actually do a real image test. Sadly not locally
        # because we have no way to log into the installed disk in this
        # case, the CI ssh key is secret.
        privkey_path = None
        if os.environ.get("CI_PRIV_SSH_KEY"):
            (privkey_path, _) = cm.enter_context(create_ssh_key())
        return _boot_qemu_iso(arch, installer_iso_path, config_file, privkey_path)


def _boot_qemu_iso(arch, installer_iso_path, config_file, privkey_path):
    cmd = [BASE_TEST_EXEC+arch, config_file]
    make_check_host_config(arch)
    # we should pass console=ttyS0 to instaler os that we see install
    # progress on the serial console, in the meantime for interactive use
    # one cans set the OSBUILD_TEST_QEMU_GUI=1 environment
    with contextlib.ExitStack() as cm:
        # we need /var/tmp here as /tmp might be on a (small) tmpfs
        tmpdir = cm.enter_context(TemporaryDirectory(dir="/var/tmp"))
        # create an (empty) target disk, truncate ensures its sparse
        # so it will not take up real disk space until things are
        # written to it
        test_disk_path = pathlib.Path(tmpdir) / "disk.img"
        with open(test_disk_path, "w", encoding="utf8") as fp:
            fp.truncate(20_000_000_000)
        # boot from installer to install to test disk, anaconda will
        # reboot automatically for the unattended-iso config.
        with QEMU(test_disk_path, cdrom=installer_iso_path) as vm:
            vm.start(wait_event="qmp:RESET", snapshot=False, use_ovmf=True, timeout_sec=ISO_BOOT_TIMEOUT)
            vm.force_stop()
        # now boot test disk and wait for ssh to come up as a minimal boot test
        with QEMU(test_disk_path, arch=arch) as vm:
            vm.start(use_ovmf=True)
            vm.wait_ssh_ready()
            if privkey_path:
                qemu_cmd_scp_and_run(vm, cmd, privkey_path)


def boot_qemu_pxe(arch, pxe_tar_path):
    with contextlib.ExitStack() as cm:
        # unpack the tar and create a combined image
        tmpdir = cm.enter_context(TemporaryDirectory(dir="/var/tmp"))
        subprocess.check_call(
            ["tar", "-C", tmpdir, "-x", "-f", pxe_tar_path])
        subprocess.check_call(
            "echo rootfs.img | cpio -H newc --quiet -L -o > rootfs.cpio", shell=True, cwd=tmpdir)
        subprocess.check_call(
            "cat initrd.img rootfs.cpio > combined.img", shell=True, cwd=tmpdir)

        # Start an HTTP server to serve the rootfs.img and terminate it after the test.
        # Explicitly terminate the HTTP server to avoid blocking on wait(), this cannot
        # be done with a context manager for subprocesses.
        http_port = get_free_port()
        http_server = subprocess.Popen(  # pylint: disable=consider-using-with
            ["python3", "-m", "http.server", f"{http_port}"],
            cwd=tmpdir,
            # prevent blocking output
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL
        )
        try:
            # test disk is unused for live OS
            test_disk_path = pathlib.Path(tmpdir) / "disk.img"
            with open(test_disk_path, "w", encoding="utf-8") as fp:
                fp.truncate(0)

            # test both the combined and HTTP rootfs variants
            for use_ovmf in use_ovmf_variants(arch):
                for root_arg, initrd_file in [
                    ("live:/rootfs.img", "combined.img"),
                    (f"live:http://10.0.2.2:{http_port}/rootfs.img", "initrd.img")
                ]:
                    append_arg = (
                        f"rd.live.image root={root_arg} console=ttyS0 "
                        f"systemd.debug-shell=ttyS0 "
                        f"systemd.mask=serial-getty@ttyS0.service "
                        f"systemd.unit=reboot.target"
                    )
                    extra_args = [
                        "-kernel", str(pathlib.Path(tmpdir) / "vmlinuz"),
                        "-initrd", str(pathlib.Path(tmpdir) / initrd_file),
                        "-append", append_arg
                    ]

                    with QEMU(test_disk_path, memory="3000", arch=arch, extra_args=extra_args) as vm:
                        # Wait for QMP RESET event instead of SSH since PXE images don't have SSH.
                        # The systemd.unit=reboot.target will cause a reboot, triggering the RESET event.
                        vm.start(wait_event="qmp:RESET", snapshot=False, use_ovmf=use_ovmf)
                        # There is really very little in the rootfs.img (i.e. no ssh, cloud-init
                        # or other things that open ports or dnf) and we can only control it via the
                        # kernel commandline. So via the "systemd.unit=reboot.target" kernel commandline
                        # above we boot and then force a reboot right away as our test. This is not great
                        # but the best we can do right now. Other options:
                        # 1. have a blueprint with sshd-server so that we can check for ssh port
                        # 2. modify vm.py to be able to talk directly to the serial console
                        #    and then run commands directly via that
                        vm.force_stop()
        finally:
            http_server.terminate()
            http_server.wait()


def get_boot_mode(distro, arch, image_type):
    """Get the boot mode for an image type from image-builder describe."""
    stdout, _ = runcmd(["go", "run", "./cmd/image-builder", "describe",
                        image_type, "--distro", distro, "--arch", arch])
    for line in stdout.decode().splitlines():
        if line.startswith("bootmode:"):
            mode = line.split(":", 1)[1].strip()
            mode_map = {
                "legacy": "legacy-bios",
                "uefi": "uefi",
                "hybrid": "uefi-preferred",
            }
            try:
                return mode_map[mode]
            except KeyError:
                raise RuntimeError(f"unknown bootmode {mode!r} for {distro}/{arch}/{image_type}") from None

    raise RuntimeError(f"bootmode not found in describe output for {distro}/{arch}/{image_type}")


def upload_to_aws(arch, image_name, image_path, boot_mode=None):
    """Upload an image to AWS via image-builder and return the AMI ID."""
    aws_config = get_aws_config()
    cmd = ["go", "run", "./cmd/image-builder", "upload",
           "--to=aws",
           "--format=json",
           "--arch", arch,
           "--aws-ami-name", image_name,
           "--aws-bucket", aws_config["bucket"],
           "--aws-region", aws_config["region"]]
    if boot_mode:
        cmd += ["--aws-boot-mode", boot_mode]
    cmd.append(image_path)
    stdout, stderr = runcmd(cmd)
    print(stderr.decode())  # status messages
    result = json.loads(stdout)
    return result["image_id"]


# pylint: disable=too-many-arguments,too-many-positional-arguments
def cmd_boot_aws(distro, arch, image_type, image_name, privkey, pubkey, image_path, script_cmd):
    make_check_host_config(arch)
    aws_config = get_aws_config()

    instance_type = aws_instance_type(arch)

    # we special case rhel 7.9 here as it doesn't 'actually exist' in the definitions
    # for image-builder
    if distro == "rhel-7.9" and image_type == "ec2":
        boot_mode = "legacy-bios"
    # bootc images aren't defined as distros so we can't request the boot mode and we
    # have no inspection capabilities, try to boot as hybrid
    elif distro.startswith("bootc"):
        boot_mode = "uefi-preferred"
    else:
        # otherwise ask for the boot mode
        boot_mode = get_boot_mode(distro, arch, image_type)

    ami_id = upload_to_aws(arch, image_name, image_path, boot_mode)
    with TemporaryDirectory() as tmpdir:
        user_data = write_cloud_init_user_data(pubkey, tmpdir)
        cmd = ["go", "run", "./cmd/boot-aws", "run",
               "--access-key-id", aws_config["key_id"],
               "--secret-access-key", aws_config["secret_key"],
               "--region", aws_config["region"],
               "--instance-type", instance_type,
               "--ami", ami_id,
               "--username", "osbuild",
               "--ssh-privkey", privkey,
               "--user-data", os.fspath(user_data),
               *script_cmd]
        runcmd_nc(cmd)


def boot_ami(distro, arch, image_type, image_path, config):
    cmd = [BASE_TEST_EXEC+arch, config]
    make_check_host_config(arch)
    with ensure_uncompressed(image_path) as raw_image_path:
        with create_ssh_key() as (privkey, pubkey):
            image_name = f"image-boot-test-{distro}-{arch}-{image_type}-" + str(uuid.uuid4())
            cmd_boot_aws(distro, arch, image_type, image_name, privkey, pubkey, raw_image_path, cmd)


def upload_to_azure(arch, image_name, image_path):
    """Upload an image to Azure via image-builder and return the image ref."""
    az_config = get_azure_config()
    cmd = ["go", "run", "./cmd/image-builder", "upload",
           "--to=azure",
           "--format=json",
           "--arch", arch,
           "--azure-client-id", az_config["client_id"],
           "--azure-client-secret", az_config["client_secret"],
           "--azure-tenant", az_config["tenant"],
           "--azure-subscription", az_config["subscription"],
           "--azure-resource-group", az_config["resource_group"],
           "--azure-image-name", image_name,
           image_path]
    stdout, stderr = runcmd(cmd)
    print(stderr.decode())  # status messages
    result = json.loads(stdout)
    return result["image_id"]

def upload_to_oci(image_name, image_path, extra_env=None):
    """Upload an image with osbuild-upload-oci and return the custom image OCID."""
    oci_config = get_oci_config()
    # Credentials are read from the temporary OCI config file.
    cmd = ["go", "run", "./cmd/osbuild-upload-oci",
           "--format=json",
           "--region", oci_config["region"],
           "--bucket-name", oci_config["bucket_name"],
           "--bucket-namespace", oci_config["bucket_namespace"],
           "--compartment-id", oci_config["compartment_id"],
           "--object-name", image_name,
           "--filename", image_path]
    stdout, stderr = runcmd(cmd, extra_env=extra_env)
    print(stderr.decode())  # status messages
    return json.loads(stdout)["image_id"]


def boot_oci(distro, arch, image_path, config):
    cmd = [BASE_TEST_EXEC+arch, config]
    make_check_host_config(arch)
    with ensure_uncompressed(image_path) as raw_image_path:
        with create_ssh_key() as (privkey, pubkey):
            name = f"{distro}-" + str(uuid.uuid4())
            oci_config = get_oci_config()
            with oci_cli_config(oci_config) as oci_config_path:
                oci_env = {"OCI_CONFIG_FILE": oci_config_path}
                image_ocid = upload_to_oci(name, raw_image_path, extra_env=oci_env)
                with TemporaryDirectory() as tmpdir:
                    pubkey_file = os.path.join(tmpdir, "authorized_keys")
                    with open(pubkey_file, "w", encoding="utf-8") as pubkey_fp:
                        pubkey_fp.write(pathlib.Path(pubkey).read_text(encoding="utf-8"))
                    run_cmd = ["go", "run", "./cmd/boot-oci", "run",
                               "--region", oci_config["region"],
                               "--compartment-id", oci_config["compartment_id"],
                               "--subnet-id", oci_config["subnet_id"],
                               "--image", image_ocid,
                               "--arch", arch,
                               "--username", "opc",
                               "--ssh-privkey", privkey,
                               "--ssh-authorized-keys-file", pubkey_file,
                               *cmd]
                    runcmd_nc(run_cmd, extra_env=oci_env)


def upload_to_gcp(distro, image_name, image_path):
    """Upload a GCE image tarball via osbuild-upload-gcp; returns the Compute image name."""
    gcp_config = get_gcp_config()
    object_name = gcp_upload_object_name()
    cmd = ["go", "run", "./cmd/osbuild-upload-gcp",
           "--bucket", gcp_config["bucket"],
           "--object", object_name,
           "--regions", gcp_config["region"],
           "--os-family", gcp_os_family(distro),
           "--image-name", image_name,
           "--image", image_path]
    cred_path = os.environ.get("GOOGLE_APPLICATION_CREDENTIALS")
    if cred_path:
        cmd.extend(["--cred-path", cred_path])
    stdout, stderr = runcmd(cmd)
    print(stderr.decode())
    print(stdout.decode())
    return image_name


def boot_gce(distro, arch, image_path, config):
    cmd = [BASE_TEST_EXEC+arch, config]
    make_check_host_config(arch)
    with create_ssh_key() as (privkey, pubkey):
        name = gcp_image_name(distro)
        image_name = upload_to_gcp(distro, name, image_path)
        gcp_config = get_gcp_config()
        with TemporaryDirectory() as tmpdir:
            pubkey_file = os.path.join(tmpdir, "authorized_keys")
            with open(pubkey_file, "w", encoding="utf-8") as pubkey_fp:
                pubkey_fp.write(pathlib.Path(pubkey).read_text(encoding="utf-8"))
            run_cmd = ["go", "run", "./cmd/boot-gcp", "run",
                       "--project", gcp_config["project"],
                       "--region", gcp_config["region"],
                       "--image", image_name,
                       "--arch", arch,
                       "--username", "osbuild",
                       "--ssh-privkey", privkey,
                       "--ssh-pubkey", pubkey_file,
                       *cmd]
            if gcp_config["zone"]:
                run_cmd.extend(["--zone", gcp_config["zone"]])
            if gcp_config["subnet"]:
                run_cmd.extend(["--subnet", gcp_config["subnet"]])
            runcmd_nc(run_cmd)


def boot_vhd(distro, arch, image_path, config):
    cmd = [BASE_TEST_EXEC+arch, config]
    make_check_host_config(arch)
    with ensure_uncompressed(image_path) as raw_image_path:
        with create_ssh_key(key_type="rsa") as (privkey, pubkey):
            # a lot of resources have <=64 character naming constraint
            name = f"{distro}-" + str(uuid.uuid4())

            az_config = get_azure_config()
            image_ref = upload_to_azure(arch, name, raw_image_path)
            cmd = ["go", "run", "./cmd/boot-azure", "run",
                   "--subscription", az_config["subscription"],
                   "--tenant", az_config["tenant"],
                   "--client-id", az_config["client_id"],
                   "--client-secret", az_config["client_secret"],
                   "--resource-group", az_config["resource_group"],
                   "--username", "osbuild",
                   "--ssh-privkey", privkey,
                   "--ssh-pubkey", pubkey,
                   "--vm-name", name,
                   "--arch", arch,
                   "--image", image_ref,
                   *cmd]
            runcmd_nc(cmd)


def boot_wsl(distro, arch, image_path, config):
    with ensure_uncompressed(image_path) as raw_image_path:
        cmd = [WSL_TEST_SCRIPT, raw_image_path, BASE_TEST_EXEC+arch, config]
        make_check_host_config(arch)
        az_config = get_wsl_config()
        with create_ssh_key(privkey_file=az_config["windows_ssh_privkey"]) as (privkey, pubkey):
            # a lot of resources have <=64 character naming constraint
            name = f"{distro}-" + str(uuid.uuid4())

            cmd = ["go", "run", "./cmd/boot-azure", "run",
                   "--subscription", az_config["subscription"],
                   "--tenant", az_config["tenant"],
                   "--client-id", az_config["client_id"],
                   "--client-secret", az_config["client_secret"],
                   "--resource-group", az_config["resource_group"],
                   "--snapshot", az_config["windows_snapshot"],
                   "--local-image", raw_image_path,
                   "--username", "azureuser",
                   "--ssh-privkey", privkey,
                   "--ssh-pubkey", pubkey,
                   "--vm-name", name,
                   "--arch", arch,
                   "--size", "Standard_D2as_v5",
                   *cmd]
            runcmd_nc(cmd)


def boot_initramfs(image_path):
    kernel = pathlib.Path("/boot") / f"vmlinuz-{os.uname().release}"
    if not kernel.is_file():
        raise RuntimeError(f"Running host kernel image not found at {kernel}")

    cmd = ["./test/scripts/boot-initramfs", str(kernel), image_path]
    try:
        result = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, timeout=INITRAMFS_BOOT_TIMEOUT, check=False)
    except subprocess.TimeoutExpired as exc:
        if exc.output:
            print(exc.output.decode(errors="replace"), end="")
        raise RuntimeError(f"Initramfs boot timed out after {INITRAMFS_BOOT_TIMEOUT}s") from exc

    output = result.stdout.decode(errors="replace")
    print(output, end="")
    result.check_returncode()
    if "image-builder initramfs: PASS" not in output.splitlines():
        raise RuntimeError("Initramfs did not report a successful boot")


# pylint: disable=too-many-branches
@log_section("Booting image")
def boot_image(search_path, build_config_path, keep_booted=False):
    image_path = find_image_file(search_path)
    build_info = read_build_info(search_path)
    distro = build_info["distro"]
    arch = build_info["arch"]
    image_type = build_info["image-type"]

    # NOTE: Some installer ISOs have embedded kickstart, but they are interactive, so we need to embed
    # a custom kickstart with non-interactive settings in it. To preserve the original kickstart content,
    # we need to read the original kickstart content from the build directory and merge it with the custom
    # kickstart content.
    iso_embedded_ks = build_info.get("iso-embedded-ks", None)
    iso_embedded_ks_path = None
    if iso_embedded_ks:
        iso_embedded_ks_path = os.path.join(search_path, iso_embedded_ks)
        if not os.path.exists(iso_embedded_ks_path):
            raise RuntimeError(
                f"'iso-embedded-ks' specified in the info.json, but file not found: {iso_embedded_ks_path}"
            )

    config = json.loads(pathlib.Path(build_config_path).read_text(encoding="utf8"))
    manifest_path = os.path.join(search_path, "manifest.json")
    if not can_boot_test(manifest_path, read_manifest(search_path),
                         image_type, arch, distro, config.get("blueprint", {})):
        print(f"SKIP: {image_type} boot tests on {arch} are not supported ({distro})")
        return

    print(f"Testing image at {image_path}")
    if image_type == "test-generic-uki":
        boot_qemu(arch, image_path, build_config_path, keep_booted=keep_booted, uki=True)
    elif image_type in ("qcow2", "generic-qcow2", "cloud-qcow2", "raw", "vmdk"):
        # Not all qcow2 types can be boot-tested, for example `server-qcow2` uses
        # initial-setup and this blocks the boot.
        boot_qemu(arch, image_path, build_config_path, keep_booted=keep_booted)
    elif image_type in ("image-installer", "minimal-installer"):
        boot_qemu_iso(arch, image_path, build_config_path)
    elif image_type in ("network-installer", "everything-network-installer", "server-network-installer",
                        "generic-iso"):
        boot_qemu_iso_no_unattended_support(
            distro, arch, image_type, image_path, build_config_path, iso_embedded_ks_path)
    elif image_type in ("pxe-tar-xz"):
        boot_qemu_pxe(arch, image_path)
    elif image_type == "initramfs":
        boot_initramfs(image_path)
    elif image_type in ("ami", "ec2", "ec2-ha", "ec2-sap", "edge-ami", "cloud-ec2"):
        boot_ami(distro, arch, image_type, image_path, build_config_path)
    elif image_type in ("vhd"):
        boot_vhd(distro, arch, image_path, build_config_path)
    elif image_type in ("oci"):
        boot_oci(distro, arch, image_path, build_config_path)
    elif image_type in ("gce", "gce-rhui", "cloud-gce"):
        boot_gce(distro, arch, image_path, build_config_path)
    elif image_type in ("wsl", "generic-wsl"):
        if distro == "fedora-41":
            print(f"{distro} {image_type} boot tests are not supported, fails on wsl import")
            return
        boot_wsl(distro, arch, image_path, build_config_path)
    else:
        raise MissingBootImplementation(f"{arch} {image_type} is missing a boot implementation.")

    print("✅ Marking boot successful")
    # amend build info with boot success
    # search_path is the root of the build path (build/build_name)
    build_info["boot-success"] = True
    write_build_info(search_path, build_info)
