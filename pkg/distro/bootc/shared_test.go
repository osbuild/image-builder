package bootc_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/runner"

	"github.com/osbuild/image-builder/pkg/bib/osinfo"
	"github.com/osbuild/image-builder/pkg/distro/bootc"
)

func TestGetDistroAndRunner(t *testing.T) {
	cases := []struct {
		id             string
		versionID      string
		expectedDistro manifest.Distro
		expectedRunner runner.Runner
		expectedErr    string
	}{
		// Happy
		{"fedora", "40", manifest.DISTRO_FEDORA, &runner.Fedora{Version: 40}, ""},
		{"centos", "9", manifest.DISTRO_EL9, &runner.CentOS{Version: 9}, ""},
		{"centos", "10", manifest.DISTRO_EL10, &runner.CentOS{Version: 10}, ""},
		{"centos", "11", manifest.DISTRO_EL11, &runner.CentOS{Version: 11}, ""},
		{"centos", "12", manifest.DISTRO_NULL, &runner.CentOS{Version: 12}, ""},
		{"ol", "9.7", manifest.DISTRO_EL9, &runner.Ol{Version: 9}, ""},
		{"ol", "10.1", manifest.DISTRO_EL10, &runner.Ol{Version: 10}, ""},
		{"ol", "10.asdf", manifest.DISTRO_EL10, &runner.Ol{Version: 10}, ""},
		{"ol", "10.1.2", manifest.DISTRO_EL10, &runner.Ol{Version: 10}, ""},
		{"ol", "11.1", manifest.DISTRO_EL11, &runner.Ol{Version: 11}, ""},
		{"ol", "12.1", manifest.DISTRO_NULL, &runner.Ol{Version: 12}, ""},
		{"rhel", "9.4", manifest.DISTRO_EL9, &runner.RHEL{Major: 9, Minor: 4}, ""},
		{"rhel", "10.4", manifest.DISTRO_EL10, &runner.RHEL{Major: 10, Minor: 4}, ""},
		{"rhel", "11.4", manifest.DISTRO_EL11, &runner.RHEL{Major: 11, Minor: 4}, ""},
		{"rhel", "12.4", manifest.DISTRO_NULL, &runner.RHEL{Major: 12, Minor: 4}, ""},
		{"toucanos", "42", manifest.DISTRO_NULL, &runner.Linux{}, ""},

		// Sad
		{"fedora", "asdf", manifest.DISTRO_NULL, nil, "cannot parse Fedora version (asdf)"},
		{"centos", "asdf", manifest.DISTRO_NULL, nil, "cannot parse CentOS version (asdf)"},
		{"ol", "10", manifest.DISTRO_NULL, nil, "invalid Oracle Linux version format: 10"},
		{"ol", "asdf.1", manifest.DISTRO_NULL, nil, "cannot parse Oracle Linux major version (asdf)"},
		{"rhel", "10", manifest.DISTRO_NULL, nil, "invalid RHEL version format: 10"},
		{"rhel", "10.asdf", manifest.DISTRO_NULL, nil, "cannot parse RHEL minor version (asdf)"},
	}

	for _, c := range cases {
		t.Run(fmt.Sprintf("%s-%s", c.id, c.versionID), func(t *testing.T) {
			osRelease := osinfo.OSRelease{
				ID:        c.id,
				VersionID: c.versionID,
			}
			distro, runner, err := bootc.GetDistroAndRunner(osRelease)
			if c.expectedErr != "" {
				assert.ErrorContains(t, err, c.expectedErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, c.expectedDistro, distro)
				assert.Equal(t, c.expectedRunner, runner)
			}
		})
	}
}

func TestGetDistroAndRunnerIDLike(t *testing.T) {
	for _, release := range []osinfo.OSRelease{
		{ID: "fail-whale", IDLike: []string{"fedora"}, VersionID: "45"},
		{ID: "bluefin", IDLike: []string{"unknown", "fedora", "centos"}, VersionID: "45"},
		{ID: "fedora", IDLike: []string{"centos"}, VersionID: "45"},
	} {
		t.Run(release.ID, func(t *testing.T) {
			d, r, err := bootc.GetDistroAndRunner(release)
			require.NoError(t, err)
			assert.Equal(t, manifest.DISTRO_FEDORA, d)
			assert.Equal(t, &runner.Fedora{Version: 45}, r)
		})
	}
}

func TestGetDistroAndRunnerIncompatibleIDLike(t *testing.T) {
	d, r, err := bootc.GetDistroAndRunner(osinfo.OSRelease{
		ID: "custom", IDLike: []string{"fedora"}, VersionID: "1.2",
	})
	require.NoError(t, err)
	assert.Equal(t, manifest.DISTRO_NULL, d)
	assert.Equal(t, &runner.Linux{}, r)
}
