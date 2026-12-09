package runner_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/osbuild/image-builder/pkg/runner"
)

func TestRHELRunnerString(t *testing.T) {
	for _, tc := range []struct {
		major uint64
		minor uint64
		want  string
	}{
		{8, 2, "org.osbuild.rhel82"},
		{9, 0, "org.osbuild.rhel90"},
		{9, 10, "org.osbuild.rhel910"},
		{10, 0, "org.osbuild.rhel100"},
		{10, 1, "org.osbuild.rhel101"},
		{11, 0, "org.osbuild.rhel1100"},
		{11, 1, "org.osbuild.rhel1101"},
		{11, 10, "org.osbuild.rhel1110"},
		{12, 0, "org.osbuild.rhel1200"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			r := runner.RHEL{Major: tc.major, Minor: tc.minor}
			assert.Equal(t, tc.want, r.String())
		})
	}
}
