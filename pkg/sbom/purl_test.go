package sbom

import (
	"testing"

	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/stretchr/testify/assert"
)

func TestRPMPURL(t *testing.T) {
	tests := []struct {
		name string
		pkg  rpmmd.Package
		want string
	}{
		{
			name: "vendor is quoted lowercase",
			pkg: rpmmd.Package{
				Name:    "ffmpeg",
				Version: "7.1.1",
				Release: "1.fc42",
				Arch:    "x86_64",
				Vendor:  "RPM Fusion",
			},
			want: "pkg:rpm/rpm%20fusion/ffmpeg@7.1.1-1.fc42?arch=x86_64",
		},
		{
			name: "no vendor means no namespace",
			pkg: rpmmd.Package{
				Name:    "widget",
				Version: "1.0",
				Release: "1",
				Arch:    "x86_64",
			},
			want: "pkg:rpm/widget@1.0-1?arch=x86_64",
		},
		{
			name: "non-zero epoch becomes a qualifier",
			pkg: rpmmd.Package{
				Name:    "emacs",
				Epoch:   1,
				Version: "27.2",
				Release: "9.el9",
				Arch:    "x86_64",
				Vendor:  "Red Hat, Inc.",
			},
			want: "pkg:rpm/red%20hat%2C%20inc./emacs@27.2-9.el9?arch=x86_64&epoch=1",
		},
		{
			name: "repository URL is taken from the download location",
			pkg: rpmmd.Package{
				Name:            "bash",
				Version:         "5.1.8",
				Release:         "9.el9",
				Arch:            "x86_64",
				Vendor:          "Red Hat, Inc.",
				Location:        "Packages/bash.rpm",
				RemoteLocations: []string{"https://user:pass@cdn.example.com/baseos/Packages/bash.rpm"},
				Repo: &rpmmd.RepoConfig{
					BaseURLs: []string{"https://unused.example.com/baseos"},
				},
			},
			want: "pkg:rpm/red%20hat%2C%20inc./bash@5.1.8-9.el9?arch=x86_64&repository_url=https://user:pass%40cdn.example.com/baseos",
		},
		{
			name: "noarch",
			pkg: rpmmd.Package{
				Name:    "tzdata",
				Version: "2024a",
				Release: "1.el9",
				Arch:    "noarch",
				Vendor:  "Red Hat, Inc.",
			},
			want: "pkg:rpm/red%20hat%2C%20inc./tzdata@2024a-1.el9?arch=noarch",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, rpmPURL(tt.pkg))
		})
	}
}
