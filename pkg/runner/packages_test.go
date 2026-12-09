package runner_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/osbuild/image-builder/pkg/runner"
)

func TestEnterpriseRunnerBuildPackages(t *testing.T) {
	for _, tc := range []struct {
		runner runner.Runner
		want   []string
	}{
		{&runner.RHEL{Major: 8}, []string{"glibc", "systemd", "platform-python", "python36"}},
		{&runner.RHEL{Major: 9}, []string{"glibc", "systemd", "platform-python", "python3"}},
		{&runner.RHEL{Major: 10}, []string{"glibc", "systemd", "platform-python", "python3"}},
		{&runner.RHEL{Major: 11}, []string{"glibc", "systemd", "python3"}},
		{&runner.RHEL{Major: 12}, []string{"glibc", "systemd", "python3"}},
		{&runner.CentOS{Version: 8}, []string{"glibc", "platform-python", "systemd", "python36"}},
		{&runner.CentOS{Version: 9}, []string{"glibc", "platform-python", "systemd", "python3"}},
		{&runner.CentOS{Version: 10}, []string{"glibc", "platform-python", "systemd", "python3"}},
		{&runner.CentOS{Version: 11}, []string{"glibc", "systemd", "python3"}},
		{&runner.CentOS{Version: 12}, []string{"glibc", "systemd", "python3"}},
	} {
		t.Run(tc.runner.String(), func(t *testing.T) {
			assert.Equal(t, tc.want, tc.runner.GetBuildPackages())
		})
	}
}
