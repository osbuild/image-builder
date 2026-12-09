package ocicloud

import (
	"crypto/rand"
	"fmt"
	"io"

	"github.com/osbuild/image-builder/pkg/cloud"
	uploadoci "github.com/osbuild/image-builder/pkg/upload/oci"
)

var _ cloud.Uploader = (*uploader)(nil)

type client interface {
	UploadStream(objectName, bucketName, namespace string, r io.Reader) error
	CreateImage(objectName, bucketName, namespace, compartmentID, imageName string) (string, error)
}

type uploader struct {
	client        client
	bucket        string
	namespace     string
	compartmentID string
	imageName     string
	objectName    string
}

// NewUploader creates an OCI uploader using the standard OCI configuration.
func NewUploader(bucket, namespace, compartmentID, imageName string) (cloud.Uploader, error) {
	client, err := uploadoci.NewClient(nil)
	if err != nil {
		return nil, err
	}

	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return nil, fmt.Errorf("failed to generate OCI object name: %w", err)
	}

	return newUploader(client, bucket, namespace, compartmentID, imageName, fmt.Sprintf("osbuild-upload-%x", suffix)), nil
}

func newUploader(client client, bucket, namespace, compartmentID, imageName, objectName string) cloud.Uploader {
	return &uploader{
		client:        client,
		bucket:        bucket,
		namespace:     namespace,
		compartmentID: compartmentID,
		imageName:     imageName,
		objectName:    objectName,
	}
}

func (u *uploader) Check(status io.Writer) error {
	return nil
}

func (u *uploader) UploadAndRegister(r io.Reader, _ uint64, status io.Writer) (*cloud.UploadResult, error) {
	fmt.Fprintln(status, "Uploading to OCI Object Storage...")
	if err := u.client.UploadStream(u.objectName, u.bucket, u.namespace, r); err != nil {
		return nil, err
	}

	fmt.Fprintln(status, "Registering OCI custom image...")
	imageID, err := u.client.CreateImage(u.objectName, u.bucket, u.namespace, u.compartmentID, u.imageName)
	if err != nil {
		return nil, err
	}

	return &cloud.UploadResult{
		Provider: "oci",
		ImageID:  imageID,
	}, nil
}
