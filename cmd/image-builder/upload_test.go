package main_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/cloud"
	"github.com/osbuild/image-builder/pkg/cloud/awscloud"
	"github.com/osbuild/image-builder/pkg/platform"

	main "github.com/osbuild/image-builder/cmd/image-builder"
	"github.com/osbuild/image-builder/internal/testutil"
	testrepos "github.com/osbuild/image-builder/test/data/repositories"
)

func skipIfNoAMISupport(t *testing.T) {
	t.Helper()
	switch arch.Current() {
	case arch.ARCH_X86_64, arch.ARCH_AARCH64:
		return
	default:
		t.Skipf("AMI image type not available for %s", arch.Current())
	}
}

func expectedBootModeForCurrentArch() platform.BootMode {
	if arch.Current() == arch.ARCH_X86_64 {
		return platform.BOOT_HYBRID
	}
	return platform.BOOT_UEFI
}

func TestUploadWithAWSMock(t *testing.T) {
	fakeDiskContent := "fake-raw-img"

	var regionName, bucketName, amiName string
	var uploadOpts *awscloud.UploaderOptions

	for _, tc := range []struct {
		fakeDiskName       string
		targetArchArg      string
		expectedUploadArch string
		expectedWarning    string
	}{
		// simple case: explicit target arch, no warning
		{"fake-disk.img", "aarch64", "aarch64", ""},
		// no target arch, detectable from filename: add note
		{"centos-9-ami-aarch64.img", "", "aarch64", `Note: using architecture "aarch64" based on image filename (use --arch to override)` + "\n"},
		// no target arch, not detectable form filename: we warn and expect host arch
		{"fake-disk.img", "", arch.Current().String(), fmt.Sprintf("WARNING: no upload architecture specified, using %q (use --arch to override)\n", arch.Current().String())},
	} {
		fakeImageFilePath := filepath.Join(t.TempDir(), tc.fakeDiskName)
		err := os.WriteFile(fakeImageFilePath, []byte(fakeDiskContent), 0600)
		assert.NoError(t, err)

		var fa fakeAwsUploader
		restore := main.MockAwscloudNewUploader(func(region string, bucket string, ami string, opts *awscloud.UploaderOptions) (cloud.Uploader, error) {
			regionName = region
			bucketName = bucket
			amiName = ami
			uploadOpts = opts
			return &fa, nil
		})
		defer restore()

		var fakeStdout, fakeStderr bytes.Buffer
		restore = main.MockOsStdout(&fakeStdout)
		defer restore()
		restore = main.MockOsStderr(&fakeStderr)
		defer restore()

		restore = main.MockOsArgs([]string{
			"upload",
			"--to=aws",
			"--aws-region=aws-region-1",
			"--aws-bucket=aws-bucket-2",
			"--aws-ami-name=aws-ami-3",
			"--arch=" + tc.targetArchArg,
			fakeImageFilePath,
		})
		defer restore()

		// to capture progress, overwrite os.Stderr entirely
		old := os.Stderr
		defer func() {
			os.Stderr = old
		}()
		r, w, err := os.Pipe()
		assert.NoError(t, err)
		defer w.Close()
		defer r.Close()
		os.Stderr = w

		err = main.Run()
		require.NoError(t, err)

		assert.NoError(t, w.Close())
		var progressBuf bytes.Buffer
		_, err = io.Copy(&progressBuf, r)
		assert.NoError(t, err)

		assert.Equal(t, regionName, "aws-region-1")
		assert.Equal(t, bucketName, "aws-bucket-2")
		assert.Equal(t, amiName, "aws-ami-3")
		expectedBootMode := platform.BOOT_HYBRID
		targetArch, err := arch.FromString(tc.expectedUploadArch)
		assert.NoError(t, err)
		assert.Equal(t, &awscloud.UploaderOptions{TargetArch: targetArch, BootMode: &expectedBootMode}, uploadOpts)

		assert.Equal(t, 0, fa.checkCalls)
		assert.Equal(t, 1, fa.uploadAndRegisterCalls)
		assert.Equal(t, fakeDiskContent, fa.uploadAndRegisterRead.String())
		// warning was passed to stderr
		assert.Contains(t, fakeStderr.String(), tc.expectedWarning)

		// progress was rendered to stderr
		assert.Contains(t, progressBuf.String(), "Uploading step")
	}
}

func TestUploadWithOCIMock(t *testing.T) {
	fakeImageFilePath := filepath.Join(t.TempDir(), "fake-disk.qcow2")
	require.NoError(t, os.WriteFile(fakeImageFilePath, []byte("fake image"), 0600))

	var bucket, namespace, compartmentID, imageName string
	uploader := fakeAwsUploader{provider: "oci"}
	restore := main.MockOCICloudNewUploader(func(gotBucket, gotNamespace, gotCompartmentID, gotImageName string) (cloud.Uploader, error) {
		bucket = gotBucket
		namespace = gotNamespace
		compartmentID = gotCompartmentID
		imageName = gotImageName
		return &uploader, nil
	})
	defer restore()

	var stdout, stderr bytes.Buffer
	restore = main.MockOsStdout(&stdout)
	defer restore()
	restore = main.MockOsStderr(&stderr)
	defer restore()
	restore = main.MockOsArgs([]string{
		"upload",
		"--to=oci",
		"--oci-bucket=bucket",
		"--oci-namespace=namespace",
		"--oci-compartment-id=compartment",
		"--oci-image-name=image",
		"--format=json",
		fakeImageFilePath,
	})
	defer restore()

	require.NoError(t, main.Run())
	assert.Equal(t, "bucket", bucket)
	assert.Equal(t, "namespace", namespace)
	assert.Equal(t, "compartment", compartmentID)
	assert.Equal(t, "image", imageName)
	assert.Equal(t, "fake image", uploader.uploadAndRegisterRead.String())
	assert.Contains(t, stdout.String(), `"provider": "oci"`)
}

func TestUploadWithAWSBootMode(t *testing.T) {
	fakeDiskContent := "fake-raw-img"

	for _, tc := range []struct {
		bootModeArg      string
		expectedBootMode *platform.BootMode
	}{
		{"legacy-bios", common.ToPtr(platform.BOOT_LEGACY)},
		{"uefi", common.ToPtr(platform.BOOT_UEFI)},
		{"uefi-preferred", common.ToPtr(platform.BOOT_HYBRID)},
	} {
		t.Run(tc.bootModeArg, func(t *testing.T) {
			fakeImageFilePath := filepath.Join(t.TempDir(), "fake-disk.img")
			err := os.WriteFile(fakeImageFilePath, []byte(fakeDiskContent), 0600)
			require.NoError(t, err)

			var uploadOpts *awscloud.UploaderOptions
			var fa fakeAwsUploader
			restore := main.MockAwscloudNewUploader(func(region string, bucket string, ami string, opts *awscloud.UploaderOptions) (cloud.Uploader, error) {
				uploadOpts = opts
				return &fa, nil
			})
			defer restore()

			var fakeStdout, fakeStderr bytes.Buffer
			restore = main.MockOsStdout(&fakeStdout)
			defer restore()
			restore = main.MockOsStderr(&fakeStderr)
			defer restore()

			restore = main.MockOsArgs([]string{
				"upload",
				"--to=aws",
				"--aws-region=aws-region-1",
				"--aws-bucket=aws-bucket-2",
				"--aws-ami-name=aws-ami-3",
				"--aws-boot-mode=" + tc.bootModeArg,
				"--arch=x86_64",
				fakeImageFilePath,
			})
			defer restore()

			err = main.Run()
			require.NoError(t, err)

			assert.Equal(t, tc.expectedBootMode, uploadOpts.BootMode)
		})
	}
}

func TestUploadCmdlineErrors(t *testing.T) {
	var fakeStderr bytes.Buffer
	restore := main.MockOsStderr(&fakeStderr)
	defer restore()

	for _, tc := range []struct {
		cmdline     []string
		expectedErr string
	}{
		{
			nil,
			`missing --to parameter, try --to=aws`,
		}, {
			[]string{"--to=aws"},
			`missing all upload configuration: ["--aws-ami-name" "--aws-bucket" "--aws-region"]`,
		},
		{
			[]string{"--to=aws", "--aws-ami-name=1"},
			`missing upload configuration: ["--aws-bucket" "--aws-region"]`,
		},
		{
			[]string{"--to=aws", "--aws-ami-name=1", "--aws-bucket=2"},
			`missing upload configuration: ["--aws-region"]`,
		},
		{
			[]string{"--to=oci"},
			`missing all upload configuration: ["--oci-bucket" "--oci-namespace" "--oci-compartment-id" "--oci-image-name"]`,
		},
		{
			[]string{"--to=oci", "--oci-bucket=1", "--oci-namespace=2"},
			`missing upload configuration: ["--oci-compartment-id" "--oci-image-name"]`,
		},
	} {
		t.Run(strings.Join(tc.cmdline, ","), func(t *testing.T) {
			cmd := append([]string{"upload"}, tc.cmdline...)
			cmd = append(cmd, "/path/to/some/image")
			restore := main.MockOsArgs(cmd)
			defer restore()

			err := main.Run()
			require.EqualError(t, err, tc.expectedErr)
		})
	}
}

func TestBuildAndUploadWithAWSMock(t *testing.T) {
	skipIfNoAMISupport(t)
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var regionName, bucketName, amiName string
	var fa fakeAwsUploader
	var uploadOpts *awscloud.UploaderOptions
	restore = main.MockAwscloudNewUploader(func(region string, bucket string, ami string, opts *awscloud.UploaderOptions) (cloud.Uploader, error) {
		regionName = region
		bucketName = bucket
		amiName = ami
		uploadOpts = opts
		return &fa, nil
	})
	defer restore()

	outputDir := t.TempDir()
	fakeOsbuildScript := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", fakeOsbuildScript)

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	restore = main.MockOsArgs([]string{
		"build",
		"--output-dir", outputDir,
		"--aws-region=aws-region-1",
		"--aws-bucket=aws-bucket-2",
		"--aws-ami-name=aws-ami-3",
		"ami",
		"--distro=centos-9",
	})
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	assert.Equal(t, regionName, "aws-region-1")
	assert.Equal(t, bucketName, "aws-bucket-2")
	assert.Equal(t, amiName, "aws-ami-3")
	expectedBootMode := expectedBootModeForCurrentArch()
	assert.Equal(t, &awscloud.UploaderOptions{BootMode: &expectedBootMode, TargetArch: arch.Current()}, uploadOpts)
	assert.Equal(t, 1, fa.checkCalls)
	assert.Equal(t, 1, fa.uploadAndRegisterCalls)
	assert.Equal(t, "fake-img-raw\n", fa.uploadAndRegisterRead.String())
}

func TestBuildAndUploadFedoraWithAWSMock(t *testing.T) {
	skipIfNoAMISupport(t)
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	var regionName, bucketName, amiName string
	var fa fakeAwsUploader
	var uploadOpts *awscloud.UploaderOptions
	restore = main.MockAwscloudNewUploader(func(region string, bucket string, ami string, opts *awscloud.UploaderOptions) (cloud.Uploader, error) {
		regionName = region
		bucketName = bucket
		amiName = ami
		uploadOpts = opts
		return &fa, nil
	})
	defer restore()

	outputDir := t.TempDir()
	fakeOsbuildScript := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", fakeOsbuildScript)

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	restore = main.MockOsArgs([]string{
		"build",
		"--output-dir", outputDir,
		"--aws-region=aws-region-1",
		"--aws-bucket=aws-bucket-2",
		"--aws-ami-name=aws-ami-3",
		"generic-ami",
		"--distro=fedora-45",
	})
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	assert.Equal(t, regionName, "aws-region-1")
	assert.Equal(t, bucketName, "aws-bucket-2")
	assert.Equal(t, amiName, "aws-ami-3")
	expectedBootMode := expectedBootModeForCurrentArch()
	assert.Equal(t, &awscloud.UploaderOptions{BootMode: &expectedBootMode, TargetArch: arch.Current()}, uploadOpts)
	assert.Equal(t, 1, fa.checkCalls)
	assert.Equal(t, 1, fa.uploadAndRegisterCalls)
	assert.Equal(t, "fake-img-raw\n", fa.uploadAndRegisterRead.String())
}

func TestBuildAmiButNotUpload(t *testing.T) {
	skipIfNoAMISupport(t)
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	fa := fakeAwsUploader{
		uploadAndRegisterErr: fmt.Errorf("upload should not be called"),
	}
	restore = main.MockAwscloudNewUploader(func(region string, bucket string, ami string, opts *awscloud.UploaderOptions) (cloud.Uploader, error) {
		return &fa, nil
	})
	defer restore()

	outputDir := t.TempDir()
	fakeOsbuildScript := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", fakeOsbuildScript)

	var fakeStdout bytes.Buffer
	restore = main.MockOsStdout(&fakeStdout)
	defer restore()

	restore = main.MockOsArgs([]string{
		"build",
		"--output-dir", outputDir,
		"ami",
		"--distro=centos-9",
	})
	defer restore()

	err := main.Run()
	require.NoError(t, err)

	assert.Equal(t, 0, fa.uploadAndRegisterCalls)
}

func TestBuildAndUploadWithAWSPartialCmdlineErrors(t *testing.T) {
	skipIfNoAMISupport(t)
	restore := main.MockManifestgenDepsolver(fakeDepsolve)
	defer restore()

	restore = main.MockManifestgenContainerResolver(fakeContainerResolver)
	defer restore()

	restore = main.MockNewRepoRegistry(testrepos.New)
	defer restore()

	outputDir := t.TempDir()
	fakeOsbuildScript := makeFakeOsbuildScript()
	testutil.MockCommand(t, "osbuild", fakeOsbuildScript)

	restore = main.MockOsArgs([]string{
		"build",
		"--output-dir", outputDir,
		// note that --aws-{ami-name,bucket} is missing
		"--aws-region=aws-region-1",
		"ami",
		"--distro=centos-9",
	})
	defer restore()

	err := main.Run()
	assert.EqualError(t, err, `missing upload configuration: ["--aws-ami-name" "--aws-bucket"]`)
}
