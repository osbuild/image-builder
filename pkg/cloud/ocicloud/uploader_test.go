package ocicloud

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeClient struct {
	uploaded      bytes.Buffer
	objectName    string
	bucket        string
	namespace     string
	compartmentID string
	imageName     string
	uploadErr     error
	createErr     error
}

func (c *fakeClient) UploadStream(objectName, bucket, namespace string, r io.Reader) error {
	c.objectName = objectName
	c.bucket = bucket
	c.namespace = namespace
	_, _ = io.Copy(&c.uploaded, r)
	return c.uploadErr
}

func (c *fakeClient) CreateImage(objectName, bucket, namespace, compartmentID, imageName string) (string, error) {
	c.objectName = objectName
	c.bucket = bucket
	c.namespace = namespace
	c.compartmentID = compartmentID
	c.imageName = imageName
	return "ocid1.image.example", c.createErr
}

func TestUploadAndRegister(t *testing.T) {
	client := &fakeClient{}
	uploader := newUploader(client, "bucket", "namespace", "compartment", "image", "object")
	var status bytes.Buffer

	result, err := uploader.UploadAndRegister(bytes.NewBufferString("image data"), 10, &status)
	require.NoError(t, err)
	assert.Equal(t, "image data", client.uploaded.String())
	assert.Equal(t, "object", client.objectName)
	assert.Equal(t, "bucket", client.bucket)
	assert.Equal(t, "namespace", client.namespace)
	assert.Equal(t, "compartment", client.compartmentID)
	assert.Equal(t, "image", client.imageName)
	assert.Equal(t, "oci", result.Provider)
	assert.Equal(t, "ocid1.image.example", result.ImageID)
	assert.Contains(t, status.String(), "Uploading to OCI Object Storage")
	assert.Contains(t, status.String(), "Registering OCI custom image")
}

func TestUploadAndRegisterErrors(t *testing.T) {
	t.Run("upload", func(t *testing.T) {
		client := &fakeClient{uploadErr: errors.New("upload failed")}
		uploader := newUploader(client, "bucket", "namespace", "compartment", "image", "object")
		_, err := uploader.UploadAndRegister(bytes.NewReader(nil), 0, io.Discard)
		assert.EqualError(t, err, "upload failed")
	})

	t.Run("register", func(t *testing.T) {
		client := &fakeClient{createErr: errors.New("register failed")}
		uploader := newUploader(client, "bucket", "namespace", "compartment", "image", "object")
		_, err := uploader.UploadAndRegister(bytes.NewReader(nil), 0, io.Discard)
		assert.EqualError(t, err, "register failed")
	})
}
