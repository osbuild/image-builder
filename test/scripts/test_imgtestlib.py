import contextlib
import json
import os
import shutil
import subprocess as sp
import tempfile
import textwrap
from unittest.mock import call, patch

import pytest

import imgtestlib as testlib

TEST_ARCHES = ["amd64", "arm64", "ppc64le", "s390x"]


def can_sudo_nopw() -> bool:
    """
    Check if we can run sudo without a password.
    """
    job = sp.run(["sudo", "-n", "true"], capture_output=True, check=False)
    return job.returncode == 0


def test_runcmd():
    stdout, stderr = testlib.run.runcmd(["/bin/echo", "hello"])
    assert stdout == b"hello\n"
    assert stderr == b""


def test_runcmd_env():
    os.environ["RUNCMD_GLOBAL_TEST_VAR"] = "global test value"
    stdout, stderr = testlib.run.runcmd(["env"], extra_env={"RUNCMD_TEST_VAR": "the test value"})
    assert b"RUNCMD_TEST_VAR=the test value\n" in stdout, "extra env var not set"
    assert b"RUNCMD_GLOBAL_TEST_VAR=global test value\n" in stdout, "global env vars not preserved"
    assert stderr == b""


def test_export_pipeline_from_build_request():
    manifest_data = {
        "build-request": {
            "image-type": "qcow2",
            "export-pipeline": "qcow2",
        },
        "manifest": {"version": "2", "pipelines": []},
    }
    assert testlib.core.export_pipeline_from_build_request(manifest_data) == "qcow2"


def test_export_pipeline_from_build_request_missing():
    with pytest.raises(ValueError, match="missing export-pipeline"):
        testlib.core.export_pipeline_from_build_request({"build-request": {}})


def test_export_pipeline_shell_flag():
    assert testlib.core.export_pipeline_shell_flag("archive") == ' --export-pipeline "archive"'


@pytest.mark.parametrize("arch,config_name,bootable", (
    ("x86_64", "initramfs-smoke", True),
    ("x86_64", "empty", False),
    ("aarch64", "initramfs-smoke", False),
))
def test_can_boot_initramfs(arch, config_name, bootable):
    with open(f"test/configs/{config_name}.json", encoding="utf-8") as config_file:
        blueprint = json.load(config_file).get("blueprint", {})
    assert testlib.core.can_boot_test("manifest.json", {}, "initramfs", arch, "fedora-44", blueprint) == bootable


@pytest.mark.parametrize("output,exit_code,expected_error", (
    (b"image-builder initramfs: PASS\r\n", 0, None),
    (b"image-builder initramfs: FAIL\r\n", 0, RuntimeError),
    (b"image-builder initramfs: PASS\r\n", 1, sp.CalledProcessError),
))
def test_boot_initramfs(tmp_path, output, exit_code, expected_error):
    build_info = {"distro": "fedora-44", "arch": "x86_64", "image-type": "initramfs"}
    testlib.build.write_build_info(tmp_path, build_info)
    (tmp_path / "manifest.json").write_text("{}", encoding="utf-8")
    image = tmp_path / f"{tmp_path.name}.initrd.img"
    image.touch()

    result = sp.CompletedProcess([], exit_code, stdout=output)
    with patch("imgtestlib.boot.pathlib.Path.is_file", return_value=True), \
         patch("imgtestlib.boot.subprocess.run", return_value=result) as mocked_run:
        context = pytest.raises(expected_error) if expected_error else contextlib.nullcontext()
        with context:
            testlib.boot.boot_image(tmp_path, "test/configs/initramfs-smoke.json")

    cmd = mocked_run.call_args.args[0]
    assert cmd == ["./test/scripts/boot-initramfs", f"/boot/vmlinuz-{os.uname().release}", str(image)]
    assert mocked_run.call_args.kwargs["timeout"] == testlib.boot.INITRAMFS_BOOT_TIMEOUT
    if expected_error is None:
        build_info["boot-success"] = True
    assert testlib.build.read_build_info(tmp_path) == build_info


@pytest.mark.parametrize("booted_uki", (True, False))
def test_boot_generic_uki(tmp_path, booted_uki):
    build_info = {"distro": "fedora-45", "arch": "x86_64", "image-type": "test-generic-uki"}
    testlib.build.write_build_info(tmp_path, build_info)
    (tmp_path / "manifest.json").write_text("{}", encoding="utf-8")
    image = tmp_path / f"{tmp_path.name}.qcow2"
    image.touch()

    release = "7.3.0-1.fc45.x86_64"
    root_uuid = "11111111-1111-1111-1111-111111111111"
    uki = f"/boot/efi/EFI/Linux/fedora-{release}.efi" if booted_uki else "/boot/efi/EFI/BOOT/BOOTX64.EFI"
    with (
        patch("imgtestlib.boot.make_check_host_config"),
        patch("imgtestlib.boot.create_ssh_key", return_value=contextlib.nullcontext(("private", "public"))),
        patch("imgtestlib.boot.make_cloud_init", return_value=contextlib.nullcontext("seed.img")),
        patch("imgtestlib.boot.qemu_cmd_scp_and_run"),
        patch("imgtestlib.boot.QEMU") as qemu,
    ):
        vm = qemu.return_value.__enter__.return_value
        vm.run.side_effect = [
            sp.CompletedProcess([], 0, stdout=output)
            for output in ("Product: systemd-boot 262", release, uki, root_uuid, f"root=UUID={root_uuid}", "")
        ]
        context = contextlib.nullcontext() if booted_uki else pytest.raises(RuntimeError, match="Type #2 UKI")
        with context:
            testlib.boot.boot_image(tmp_path, "test/configs/empty.json")

    vm.start.assert_called_once_with(use_ovmf=True)
    if booted_uki:
        vm.run.assert_any_call(("test", "-d", f"/usr/lib/modules/{release}/kernel"), user="osbuild", keyfile="private")
        build_info["boot-success"] = True
    assert testlib.build.read_build_info(tmp_path) == build_info


def test_aws_instance_type():
    assert testlib.boot.aws_instance_type("x86_64") == "t3.small"
    assert testlib.boot.aws_instance_type("aarch64") == "t4g.medium"
    assert testlib.boot.aws_instance_type("X86_64") == "t3.small"
    with pytest.raises(RuntimeError, match="no EC2 instance type configured"):
        testlib.boot.aws_instance_type("ppc64le")


@pytest.mark.parametrize("arch,instance_type", (
    ("x86_64", "t3.small"),
    ("aarch64", "t4g.medium"),
))
def test_cmd_boot_aws_passes_instance_type(arch, instance_type):
    aws_config = {
        "key_id": "key-id",
        "secret_key": "secret-key",
        "bucket": "bucket",
        "region": "us-east-1",
    }
    # we need to patch the functions that were imported into the boot namespace, not the originals
    with patch("imgtestlib.boot.make_check_host_config"), \
         patch("imgtestlib.boot.get_aws_config", return_value=aws_config), \
         patch("imgtestlib.boot.get_boot_mode", return_value="uefi"), \
         patch("imgtestlib.boot.upload_to_aws", return_value="ami-0123456789"), \
         patch("imgtestlib.boot.write_cloud_init_user_data", return_value="/fake/user-data"), \
         patch("imgtestlib.boot.runcmd_nc") as mocked_runcmd_nc:
        testlib.boot.cmd_boot_aws("fedora-44", arch, "ami", "image-name", "/fake/privkey", "/fake/pubkey",
                                  "/fake/image.raw", [testlib.boot.BASE_TEST_EXEC + arch, "config.json"])

    cmd = mocked_runcmd_nc.call_args.args[0]
    assert "--arch" not in cmd
    assert cmd[cmd.index("--instance-type") + 1] == instance_type


def test_bootc_source_from_distro():
    assert testlib.bootcsource.bootc_source_from_distro("bootc-rhel-10.2") == "rhel-10"
    assert testlib.bootcsource.bootc_source_from_distro("bootc-fedora-44") == "fedora-44"
    assert testlib.bootcsource.bootc_source_from_distro("fedora-41") is None


def test_resolve_fedora_44_bootc_refs():
    ref = "quay.io/fedora/fedora-bootc:44"
    assert testlib.bootcsource.resolve_bootc_source_ref("fedora-44", "x86_64", "qcow2") == ref
    assert testlib.bootcsource.resolve_bootc_source_ref("fedora-44", "x86_64", "ami") == ref


def test_resolve_rhel_10_bootc_refs():
    azure_ref = (
        "quay.io/redhat-services-prod/insights-management-tenant/"
        "image-builder-bootc-foundry/rhel-10-azure:latest"
    )
    assert testlib.bootcsource.resolve_bootc_source_ref("rhel-10", "x86_64", "vhd") == azure_ref
    assert testlib.bootcsource.bootc_image_types_for_source("rhel-10") == ["vhd"]


def test_quay_auth_extra_env_skips_public_images():
    ref = "quay.io/fedora/fedora-bootc:44"
    assert not testlib.bootcsource.quay_auth_extra_env([ref])


def test_ensure_quay_auth_file_uses_existing_file(tmp_path, monkeypatch):
    secure_dir = tmp_path / ".secure_files"
    secure_dir.mkdir()
    auth_file = secure_dir / "quay-auth.json"
    auth_file.write_text('{"auths":{"quay.io":{"auth":"dGVzdDpzZWNyZXQ="}}}', encoding="utf-8")
    monkeypatch.chdir(tmp_path)

    assert testlib.bootcsource.ensure_quay_auth_file() == str(auth_file.resolve())


def test_quay_auth_extra_env_uses_secure_file(tmp_path, monkeypatch):
    ref = (
        "quay.io/redhat-services-prod/insights-management-tenant/"
        "image-builder-bootc-foundry/rhel-10-azure:latest"
    )
    secure_dir = tmp_path / ".secure_files"
    secure_dir.mkdir()
    auth_file = secure_dir / "quay-auth.json"
    auth_file.write_text('{"auths":{"quay.io":{"auth":"dGVzdDpzZWNyZXQ="}}}', encoding="utf-8")
    monkeypatch.chdir(tmp_path)

    env = testlib.bootcsource.quay_auth_extra_env([ref])

    assert env == {"REGISTRY_AUTH_FILE": str(auth_file.resolve())}


def test_resolve_bootc_source():
    entry = testlib.bootcsource.resolve_bootc_source("fedora-44", "x86_64")
    assert entry["ref"] == "quay.io/fedora/fedora-bootc:44"
    assert entry["default_fs"] == "ext4"


def test_resolve_bootc_options_includes_default_fs():
    opts = testlib.build.resolve_bootc_options({}, "bootc-fedora-44", "x86_64", "ami")
    assert opts["ref"] == "quay.io/fedora/fedora-bootc:44"
    assert opts["default_fs"] == "ext4"


def test_config_to_cli_args_bootc_default_fs():
    args = testlib.build.config_to_cli_args({"blueprint": {}}, {
        "ref": "quay.io/fedora/fedora-bootc:44",
        "default_fs": "ext4",
    })
    assert "--bootc-ref=quay.io/fedora/fedora-bootc:44" in args
    assert "--bootc-default-fs=ext4" in args


def test_list_bootc_source_arches():
    arches = testlib.bootcsource.list_bootc_source_arches("fedora-44")
    assert arches == ["x86_64"]


def test_resolve_bootc_source_rejects_string_entry(tmp_path, monkeypatch):
    source_dir = tmp_path / "bootcrefs"
    source_dir.mkdir()
    (source_dir / "bad.json").write_text('{"x86_64": "quay.io/example/bootc:latest"}', encoding="utf-8")
    monkeypatch.setattr(testlib.bootcsource, "BOOTCREFS_PATH", os.fspath(source_dir))

    with pytest.raises(TypeError, match="must be an object"):
        testlib.bootcsource.resolve_bootc_source("bad", "x86_64")


def test_resolve_bootc_source_requires_ref(tmp_path, monkeypatch):
    source_dir = tmp_path / "bootcrefs"
    source_dir.mkdir()
    (source_dir / "bad.json").write_text('{"x86_64": {"build_ref": "quay.io/example/toolbox:latest"}}',
                                         encoding="utf-8")
    monkeypatch.setattr(testlib.bootcsource, "BOOTCREFS_PATH", os.fspath(source_dir))

    with pytest.raises(ValueError, match="must define a non-empty 'ref' string"):
        testlib.bootcsource.resolve_bootc_source_ref("bad", "x86_64")


def test_resolve_ref_from_entry_returns_derived_refs():
    entry = {
        "ref": "quay.io/example/base:latest",
        "derived_refs": {
            "disk": "quay.io/example/disk:latest",
            "installer": "quay.io/example/installer:latest",
        },
    }
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "qcow2") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "raw") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "bootc-installer") == "quay.io/example/installer:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "ami") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "gce") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "vhd") == "quay.io/example/disk:latest"


def test_resolve_ref_from_entry_cloud_specific_derived_refs():
    entry = {
        "ref": "registry.redhat.io/rhel10/rhel-bootc:latest",
        "derived_refs": {
            "disk": "quay.io/example/disk:latest",
            "installer": "quay.io/example/installer:latest",
            "ami": "quay.io/example/ami:latest",
            "vhd": "quay.io/example/vhd:latest",
            "gce": "quay.io/example/gce:latest",
        },
    }
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "ami") == "quay.io/example/ami:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "gce") == "quay.io/example/gce:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "vhd") == "quay.io/example/vhd:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "qcow2") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "raw") == "quay.io/example/disk:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "bootc-installer") == "quay.io/example/installer:latest"


def test_resolve_ref_from_entry_no_derived_refs():
    entry = {"ref": "quay.io/example/base:latest"}
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "qcow2") == "quay.io/example/base:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "raw") == "quay.io/example/base:latest"
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "vhd") is None
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "ami") is None
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64", "gce") is None
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "bootc-installer") is None
    assert testlib.bootcsource.resolve_ref_from_entry(
        entry, "src", "x86_64", "generic-iso") is None
    assert testlib.bootcsource.resolve_ref_from_entry(entry, "src", "x86_64") == "quay.io/example/base:latest"


def test_read_seed():
    # check that it's read without error - no need to test the value itself
    seed_env = testlib.testenv.rng_seed_env()
    assert "OSBUILD_TESTING_RNG_SEED" in seed_env


@pytest.mark.parametrize("kwargs,expected", (
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
        },
        "osbuild-ref-abc123/runner-fedora-41/"
    ),
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
        },
        "osbuild-ref-abc123/runner-fedora-41/fedora-41/"
    ),
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "arch": "x86_64",
        },
        "osbuild-ref-abc123/runner-fedora-41/fedora-41/x86_64/"
    ),
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "arch": "x86_64",
            "manifest_id": "abc123123",
        },
        "osbuild-ref-abc123/runner-fedora-41/fedora-41/x86_64/manifest-id-abc123123/"
    ),
    # Optional arg 'distro' not specified, thus following optional args 'arch' and 'manifest_id' are ignored
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
            "arch": "x86_64",
            "manifest_id": "abc123123"
        },
        "osbuild-ref-abc123/runner-fedora-41/"
    ),
    # Optional arg 'arch' not specified, thus following optional arg 'manifest_id' is ignored
    (
        {
            "osbuild_ref": "abc123",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "manifest_id": "abc123123"
        },
        "osbuild-ref-abc123/runner-fedora-41/fedora-41/"
    ),
    # default osbuild_ref
    (
        {
            "runner_distro": "fedora-41",
        },
        "osbuild-ref-abcdef123456/runner-fedora-41/"
    ),
    # default runner_distro
    (
        {
            "osbuild_ref": "abc123",
        },
        "osbuild-ref-abc123/runner-fedora-999/"
    ),
    # default osbuild_ref and runner_distro
    (
        {},
        "osbuild-ref-abcdef123456/runner-fedora-999/"
    ),
))
def test_gen_build_info_dir_path_prefix(kwargs, expected):
    # we need to patch the functions that were imported into the cache namespace, not the originals in .testenv
    with patch("imgtestlib.cache.get_ci_runner_distro_for", return_value="fedora-999"), \
         patch("imgtestlib.cache.get_osbuild_commit", return_value="abcdef123456"):
        assert testlib.cache.gen_build_info_dir_path_prefix(**kwargs) == expected


@pytest.mark.parametrize("kwargs,expected", (
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "arch": "aarch64",
            "manifest_id": "abc123"
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/fedora-41/aarch64/manifest-id-abc123/",
    ),
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "arch": "aarch64",
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/fedora-41/aarch64/",
    ),
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/fedora-41/",
    ),
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/",
    ),
    # Optional arg 'distro' not specified, thus following optional args 'arch' and 'manifest_id' are ignored
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
            "arch": "aarch64",
            "manifest_id": "abc123"
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/",
    ),
    # Optional arg 'arch' not specified, thus following optional arg 'manifest_id' is ignored
    (
        {
            "osbuild_ref": "abcdef123456",
            "runner_distro": "fedora-41",
            "distro": "fedora-41",
            "manifest_id": "abc123"
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX +
        "/osbuild-ref-abcdef123456/runner-fedora-41/fedora-41/",
    ),
    # default osbuild_ref
    (
        {
            "runner_distro": "fedora-41",
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX + "/osbuild-ref-abcdef123456/runner-fedora-41/"
    ),
    # default runner_distro
    (
        {
            "osbuild_ref": "abc123",
        },
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX + "/osbuild-ref-abc123/runner-fedora-999/"
    ),
    # default osbuild_ref and runner_distro
    (
        {},
        testlib.cache.S3_BUCKET + "/" + testlib.cache.S3_PREFIX + "/osbuild-ref-abcdef123456/runner-fedora-999/"
    ),
))
def test_gen_build_info_s3_dir_path(kwargs, expected):
    # we need to patch the functions that were imported into the cache namespace, not the originals in .testenv
    with patch("imgtestlib.cache.get_ci_runner_distro_for", return_value="fedora-999"), \
         patch("imgtestlib.cache.get_osbuild_commit", return_value="abcdef123456"):
        assert testlib.cache.gen_build_info_s3_dir_path(**kwargs) == expected


test_container = "registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/manifest-list-test"

manifest_list_digest = "sha256:11b8172c893595bfcdea054e15457deb54f208afdaf16a602d05fad8e1f6adc1"

# manifest IDs for
#  registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/manifest-list-test:latest
manifest_ids = {
    "amd64": "sha256:78bd1e02fb7b18fbcec064ec10eba0dabfbe94ab6c4513f4edf9e8c8e13396a5",
    "arm64": "sha256:33d37d6b9a9ce7935494d053a0777ec7f764a75ad623a6f1e5285eb5ab785b6b",
    "ppc64le": "sha256:8583990f74a6909c4267ba4e75a2e16c52c41c2a23bf237e12d980846c41efc3",
    "s390x": "sha256:e34cb0973da8876807f945d9c0869c419b364cbcc5a1c069366cf370c429dbda",
}

# image IDs for
#  registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/manifest-list-test:latest
image_ids = {
    "amd64": "sha256:d0f28374e1a9b1ae28d543cadd0916b8ee4f8619a834900a964961a188bc16c4",
    "arm64": "sha256:d012c8612b9c700f7651aca3f6b0853077ea97c306b97fd614c846929cc28ac4",
    "ppc64le": "sha256:55da7d7b0a5a4585d40f4fe1922c6d42d99868d9f05aca6c879b7a9ea26693bc",
    "s390x": "sha256:5bf4c5066f83f30a20b934cee2b6e84e4eb8c44362409776fe7376289ae52acd",
}


@pytest.mark.parametrize("arch", TEST_ARCHES)
def test_skopeo_inspect_id_manifest_list(arch):
    transport = "docker://"
    image_id = image_ids[arch]
    assert testlib.core.skopeo_inspect_id(f"{transport}{test_container}:latest", arch) == image_id
    assert testlib.core.skopeo_inspect_id(f"{transport}{test_container}@{manifest_list_digest}", arch) == image_id


@pytest.mark.parametrize("arch", TEST_ARCHES)
def test_skopeo_inspect_image_manifest(arch):
    transport = "docker://"
    manifest_id = manifest_ids[arch]
    image_id = image_ids[arch]
    # arch arg to skopeo_inspect_id doesn't matter here
    assert testlib.core.skopeo_inspect_id(f"{transport}{test_container}@{manifest_id}", arch) == image_id


@pytest.mark.skipif(not can_sudo_nopw(), reason="requires passwordless sudo")
@pytest.mark.parametrize("arch", TEST_ARCHES)
@pytest.mark.skip("disabled")  # disabled: fails in github action - needs work
def test_skopeo_inspect_localstore(arch):
    transport = "containers-storage:"
    image = "registry.gitlab.com/redhat/services/products/image-builder/ci/osbuild-composer/manifest-list-test:latest"
    with tempfile.TemporaryDirectory() as tmpdir:
        testlib.run.runcmd(["sudo", "podman", "pull",
                            f"--arch={arch}", "--storage-driver=vfs", f"--root={tmpdir}", image])

        # arch arg to skopeo_inspect_id doesn't matter here
        assert testlib.core.skopeo_inspect_id(f"{transport}[vfs@{tmpdir}]{image}", arch) == image_ids[arch]


def _make_build_dir(tmpdir: str, build_name: str) -> str:
    build_dir = os.path.join(tmpdir, build_name)
    os.makedirs(build_dir)
    return build_dir


def test_find_image_file_single_export():
    """Test find_image_file finds a single image artifact (e.g. qcow2)."""
    with tempfile.TemporaryDirectory() as tmpdir:
        build_name = "fedora_41-x86_64-qcow2-empty"
        build_dir = _make_build_dir(tmpdir, build_name)

        image_file = os.path.join(build_dir, f"{build_name}.qcow2")
        with open(image_file, "w", encoding="utf-8") as f:
            f.write("fake image")

        assert testlib.core.find_image_file(build_dir) == image_file


def test_find_image_file_multiple_pipelines_one_export():
    """Test find_image_file ignores metadata when only one image artifact exists."""
    with tempfile.TemporaryDirectory() as tmpdir:
        build_name = "fedora_41-x86_64-archive-empty"
        build_dir = _make_build_dir(tmpdir, build_name)

        image_file = os.path.join(build_dir, f"{build_name}.tar")
        with open(image_file, "w", encoding="utf-8") as f:
            f.write("fake archive")

        for name in (
            "manifest.json",
            "info.json",
            f"{build_name}.osbuild-manifest.json",
            f"{build_name}.buildlog",
        ):
            with open(os.path.join(build_dir, name), "w", encoding="utf-8") as f:
                f.write("{}")

        assert testlib.core.find_image_file(build_dir) == image_file


def test_find_image_file_no_files_in_export():
    """Test find_image_file raises error when only metadata files are present."""
    with tempfile.TemporaryDirectory() as tmpdir:
        build_name = "fedora_41-x86_64-qcow2-empty"
        build_dir = _make_build_dir(tmpdir, build_name)

        for name in (
            "manifest.json",
            "info.json",
            f"{build_name}.osbuild-manifest.json",
        ):
            with open(os.path.join(build_dir, name), "w", encoding="utf-8") as f:
                f.write("{}")

        # Should raise error about no files in export dir
        with pytest.raises(RuntimeError, match="Expected exactly one image artifact"):
            testlib.core.find_image_file(build_dir)


def test_find_image_file_multiple_files_in_export():
    """Test find_image_file raises error when multiple image artifacts share the build prefix."""
    with tempfile.TemporaryDirectory() as tmpdir:
        build_name = "fedora_41-x86_64-qcow2-empty"
        build_dir = _make_build_dir(tmpdir, build_name)

        for ext in ("qcow2", "raw"):
            with open(os.path.join(build_dir, f"{build_name}.{ext}"), "w", encoding="utf-8") as f:
                f.write("fake image")

        with pytest.raises(RuntimeError, match="Expected exactly one image artifact"):
            testlib.core.find_image_file(build_dir)


def test_get_free_port():
    port_nr = testlib.vm.get_free_port()
    assert 1024 < port_nr < 65535


@patch("time.sleep")
def test_wait_ssh_ready_sleeps_no_connection(mocked_sleep):
    free_port = testlib.vm.get_free_port()
    with pytest.raises(ConnectionRefusedError):
        testlib.vm.wait_ssh_ready("localhost", free_port, sleep=0.1, max_wait_sec=0.35)
    assert mocked_sleep.call_args_list == [call(0.1), call(0.1), call(0.1)]


@pytest.mark.skipif(not shutil.which("nc"), reason="needs nc")
def test_wait_ssh_ready_sleeps_wrong_reply():
    free_port = testlib.vm.get_free_port()
    with contextlib.ExitStack() as cm:
        with sp.Popen(
            f"echo not-ssh | nc -vv -l {free_port}",
            shell=True,
            stdout=sp.PIPE,
            stderr=sp.STDOUT,
            encoding="utf-8",
        ) as p:
            cm.callback(p.kill)
            # wait for nc to be ready
            while True:
                # netcat tranditional uses "listening", others "Listening"
                # so just omit the first char
                if "istening " in p.stdout.readline():
                    break
            # now connect
            with patch("time.sleep") as mocked_sleep:
                with pytest.raises(ConnectionRefusedError):
                    testlib.vm.wait_ssh_ready("localhost", free_port, sleep=0.1, max_wait_sec=0.55)
                assert mocked_sleep.call_args_list == [
                    call(0.1), call(0.1), call(0.1), call(0.1), call(0.1)]


class MockVM(testlib.vm.VM):
    _address = None
    _ssh_port = None

    def start(self):
        pass

    def force_stop(self):
        pass

    def running(self):
        return True

    def set_ssh(self, address, port):
        self._address = address
        self._ssh_port = port


def make_fake_ssh(fake_bin_path, extra_script=""):
    mock_ssh = fake_bin_path / "ssh"
    mock_ssh.write_text(textwrap.dedent(f"""\
    #!/bin/bash -e
    echo "calling $0 with: $@"
    {extra_script}
    """))
    mock_ssh.chmod(0o755)
    return mock_ssh


def test_ssh_calls_cmd_happy(tmp_path, monkeypatch):
    monkeypatch.setenv("PATH", os.fspath(tmp_path), prepend=os.pathsep)
    make_fake_ssh(tmp_path)
    vm = MockVM()
    res = vm.run(["cmd1", "arg1", "arg2"], user="user1", keyfile="keyfile1")
    assert res.returncode == 0
    assert res.stdout.endswith("cmd1 arg1 arg2\n")


def test_ssh_calls_cmd_happy_single_cmd(tmp_path, monkeypatch):
    monkeypatch.setenv("PATH", os.fspath(tmp_path), prepend=os.pathsep)
    make_fake_ssh(tmp_path)
    vm = MockVM()
    res = vm.run("true", user="user1", keyfile="keyfile1")
    assert res.returncode == 0
    assert res.stdout.endswith("true\n")


def test_ssh_calls_cmd_happy_quoting_works(tmp_path, monkeypatch):
    monkeypatch.setenv("PATH", os.fspath(tmp_path), prepend=os.pathsep)
    make_fake_ssh(tmp_path)
    vm = MockVM()
    res = vm.run("this needs quoting", user="user1", keyfile="keyfile1")
    assert res.returncode == 0
    assert res.stdout.endswith("'this needs quoting'\n")


def test_ssh_calls_cmd_sad(tmp_path, monkeypatch):
    monkeypatch.setenv("PATH", os.fspath(tmp_path), prepend=os.pathsep)
    make_fake_ssh(tmp_path, """ echo bad-output ; if [ "${@: -1}" = "bad-cmd" ]; then exit 42; fi """)
    vm = MockVM()
    with pytest.raises(sp.CalledProcessError) as e:
        vm.run("bad-cmd", user="user1", keyfile="keyfile1")
    assert e.value.returncode == 42
    assert e.value.stdout.endswith("bad-output\n")


@patch("time.sleep")
def test_ssh_calls_retries(mocked_sleep, tmp_path, monkeypatch, capsys):
    monkeypatch.setenv("PATH", os.fspath(tmp_path), prepend=os.pathsep)
    make_fake_ssh(tmp_path, "echo ssh-very-sad; exit 21")
    vm = MockVM()
    with pytest.raises(RuntimeError) as e:
        vm.run(["cmd1", "arg1", "arg2"], user="user1", keyfile="keyfile1")
    assert str(e.value) == "no ssh after 30 retries of 10s"
    assert mocked_sleep.call_args_list == 30 * [call(10)]
    assert capsys.readouterr().err == "\n".join([
        f"ssh not ready {i+1}/30: Command 'true' returned non-zero exit status 21."
        for i in range(30)
    ]) + "\n"


def test_wait_ssh_ready_timeout():
    vm = MockVM()
    vm.set_ssh("localhost", testlib.vm.get_free_port())
    with pytest.raises(ConnectionRefusedError) as e:
        vm.wait_ssh_ready(timeout_sec=3)
    assert "after 3s" in str(e.value)


@pytest.mark.parametrize("runner,distro", (
    (
        "aws/fedora-44-x86_64",
        "fedora-44"
    ),
    (
        "aws/fedora-44-x86_64-kvm",
        "fedora-44"
    ),
    (
        "aws/centos-stream-9-x86_64",
        "centos-stream-9",
    ),
    (
        "aws/centos-stream-9-x86_64-kvm",
        "centos-stream-9",
    ),
    (
        "aws/centos-stream-9-aarch64",
        "centos-stream-9",
    ),
    (
        "aws/fedora-44-aarch64",
        "fedora-44"
    ),
))
def test_get_ci_runner_distro_for(runner, distro):
    with patch("imgtestlib.testenv.get_ci_runner_for", return_value=runner):
        assert testlib.testenv.get_ci_runner_distro_for("", "", "") == distro


def test_gcp_os_family():
    assert testlib.boot.gcp_os_family("rhel-8.10") == "rhel-8"
    assert testlib.boot.gcp_os_family("rhel-9.4") == "rhel-9"
    assert testlib.boot.gcp_os_family("rhel-10.0") == "rhel-10"
    assert testlib.boot.gcp_os_family("fedora-44") == "fedora"


def test_gcp_image_name():
    name = testlib.boot.gcp_image_name("rhel-10.3")
    assert name.startswith("rhel-10-3-")
    assert all(char.islower() or char.isdigit() or char == "-" for char in name)


def test_gcp_upload_object_name():
    assert testlib.boot.gcp_upload_object_name().endswith(".tar.gz")


def test_get_gcp_config_allows_discovered_zone_and_subnet(monkeypatch):
    monkeypatch.setenv("GCP_PROJECT", "cockpituous")
    monkeypatch.setenv("GCP_BUCKET", "test-bucket")
    monkeypatch.setenv("GCP_REGION", "us")
    monkeypatch.delenv("GCP_ZONE", raising=False)
    monkeypatch.delenv("GCP_SUBNET", raising=False)

    assert testlib.boot.get_gcp_config() == {
        "project": "cockpituous",
        "bucket": "test-bucket",
        "region": "us",
        "zone": None,
        "subnet": None,
    }
