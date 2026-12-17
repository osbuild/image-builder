package rpmmd_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/rpmmd"
)

func TestRepoConfigMarshalEmpty(t *testing.T) {
	repoCfg := &rpmmd.RepoConfig{}
	js, err := json.Marshal(repoCfg)
	assert.NoError(t, err)
	assert.Equal(t, string(js), `{}`)
}

func TestRepoConfigUnmarshalHappy(t *testing.T) {
	testCases := []struct {
		name string
		json string
		repo rpmmd.Repository
	}{
		{
			name: "single-baseurl",
			json: `{"baseurl":"http://example.com/repo"}`,
			repo: rpmmd.Repository{BaseURL: []string{"http://example.com/repo"}},
		},
		{
			name: "multiple-baseurls",
			json: `{"baseurl":["http://example.com/repo1", "http://example.com/repo2"]}`,
			repo: rpmmd.Repository{BaseURL: []string{"http://example.com/repo1", "http://example.com/repo2"}},
		},
		{
			name: "empty",
			json: `{}`,
			repo: rpmmd.Repository{},
		},
		{
			name: "ignore-ssl",
			json: `{"ignore_ssl":true}`,
			repo: rpmmd.Repository{IgnoreSSL: common.ToPtr(true)},
		},
		{
			name: "verify-ssl",
			json: `{"ignore_ssl":false}`,
			repo: rpmmd.Repository{IgnoreSSL: common.ToPtr(false)},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var repos rpmmd.Repository
			err := yaml.Unmarshal([]byte(tc.json), &repos)
			assert.NoError(t, err)
			assert.Equal(t, tc.repo, repos)

			configs, err := rpmmd.LoadRepositoriesFromReader(strings.NewReader(`{"aarch64":[` + tc.json + `]}`))
			require.NoError(t, err)
			require.Len(t, configs["aarch64"], 1)
			assert.Equal(t, tc.repo.IgnoreSSL, configs["aarch64"][0].IgnoreSSL)
		})
	}
}

func TestRepoConfigUnmarshalSad(t *testing.T) {
	testCases := []struct {
		name        string
		json        string
		expectedErr string
	}{
		{
			name:        "wrong type",
			json:        `{"baseurl":true}`,
			expectedErr: `unexpected type for baseurl: bool`,
		},
		{
			name:        "wrong baseurl list content",
			json:        `{"baseurl": ["url1", 2.71]}`,
			expectedErr: `unexpected non-string value 2.71 in baseurl list`,
		},
		{
			name:        "wrong json",
			json:        `all-wrong`,
			expectedErr: `cannot unmarshal string into Go value of type struct`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			var repos rpmmd.Repository
			err := yaml.Unmarshal([]byte(tc.json), &repos)
			assert.ErrorContains(t, err, tc.expectedErr)
		})
	}
}

func TestParseDNFConfig(t *testing.T) {
	testCases := []struct {
		name          string
		ini           string
		expectedRepos []rpmmd.RepoConfig
		expectedErr   string
	}{
		{
			name: "one-baseurl",
			ini: `[fedora]
			name=Fedora
			baseurl=https://example.com/`,
			expectedRepos: []rpmmd.RepoConfig{{
				Name:     "Fedora",
				BaseURLs: []string{"https://example.com/"},
			}},
		},
		{
			name: "two-baseurls",
			ini: `[fedora]
			name=Fedora
			enabled=1
			baseurl=https://example.com/1, https://example.com/2`,
			expectedRepos: []rpmmd.RepoConfig{{
				Name:     "Fedora",
				Enabled:  common.ToPtr(true),
				BaseURLs: []string{"https://example.com/1", "https://example.com/2"},
			}},
		},
		{
			name: "metalink",
			ini: `[fedora]
			name=Fedora
			enabled=1
			metalink=https://example.com/`,
			expectedRepos: []rpmmd.RepoConfig{{
				Name:     "Fedora",
				Enabled:  common.ToPtr(true),
				Metalink: "https://example.com/",
			}},
		},
		{
			name: "mirrorlist",
			ini: `[fedora]
			name=Fedora
			enabled=1
			mirrorlist=https://example.com/`,
			expectedRepos: []rpmmd.RepoConfig{{
				Name:       "Fedora",
				Enabled:    common.ToPtr(true),
				MirrorList: "https://example.com/",
			}},
		},
		{
			name: "gpgkeys",
			ini: `[fedora]
			name=Fedora
			enabled=1
			mirrorlist=https://example.com/
			gpgcheck=1
			gpgkey=file:///usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$releasever-$basearch`,
			expectedRepos: []rpmmd.RepoConfig{{
				Name:       "Fedora",
				Enabled:    common.ToPtr(true),
				CheckGPG:   common.ToPtr(true),
				MirrorList: "https://example.com/",
				GPGKeys:    []string{"file:///usr/share/pki/rpm-gpg/RPM-GPG-KEY-fedora-$releasever-$basearch"},
			}},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			repos, err := rpmmd.ParseDNFConfig([]byte(tc.ini))
			if tc.expectedErr == "" {
				require.NoError(t, err)
				assert.Equal(t, tc.expectedRepos, repos)
			} else {
				require.ErrorContains(t, err, tc.expectedErr)
			}
		})
	}
}
