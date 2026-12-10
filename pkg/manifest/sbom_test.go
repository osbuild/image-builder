package manifest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/osbuild/image-builder/pkg/sbom"
)

type sbomTestPipeline struct {
	name         string
	build        bool
	solved       bool
	transactions [][]string
}

type sbomTestEntry struct {
	pipeline string
	kind     SBOMKind
	packages []string
}

func TestManifestSBOM(t *testing.T) {
	creator := sbom.Creator{Tool: sbom.ToolInfo{Name: "fixture", Version: "1"}}
	for _, tc := range []struct {
		name      string
		bootstrap bool
		pipelines []sbomTestPipeline
		want      []sbomTestEntry
	}{
		{
			name: "unsolved pipelines are left out",
			pipelines: []sbomTestPipeline{
				{
					name: "skipped",
				},
				{
					name:   "os",
					solved: true,
				},
			},
			want: []sbomTestEntry{
				{
					pipeline: "os",
					kind:     SBOMKindPayload,
					packages: nil,
				},
			},
		},
		{
			name: "empty depsolve has no packages",
			pipelines: []sbomTestPipeline{
				{
					name:   "os",
					solved: true,
					transactions: [][]string{
						{},
					},
				},
			},
			want: []sbomTestEntry{
				{
					pipeline: "os",
					kind:     SBOMKindPayload,
				},
			},
		},
		{
			name: "transactions in one pipeline share a document",
			pipelines: []sbomTestPipeline{
				{
					name:   "os",
					solved: true,
					transactions: [][]string{
						{"first"},
						{"second"},
					},
				},
			},
			want: []sbomTestEntry{
				{
					pipeline: "os",
					kind:     SBOMKindPayload,
					packages: []string{"first", "second"},
				},
			},
		},
		{
			name:      "kind and order follow the manifest",
			bootstrap: true,
			pipelines: []sbomTestPipeline{
				{
					name:   "build",
					build:  true,
					solved: true,
					transactions: [][]string{
						{"build-tool"},
					},
				},
				{
					name: "unsolved",
				},
				{
					name:   "installer",
					solved: true,
					transactions: [][]string{
						{"installer-tool"},
					},
				},
				{
					name:   "os",
					solved: true,
					transactions: [][]string{
						{"shell", "shared"},
						{"shared"},
					},
				},
			},
			want: []sbomTestEntry{
				{
					pipeline: "bootstrap-buildroot",
					kind:     SBOMKindBuild,
				},
				{
					pipeline: "build",
					kind:     SBOMKindBuild,
					packages: []string{"build-tool"},
				},
				{
					pipeline: "installer",
					kind:     SBOMKindPayload,
					packages: []string{"installer-tool"},
				},
				{
					pipeline: "os",
					kind:     SBOMKindPayload,
					packages: []string{"shared", "shell"},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mf := New()
			var build Build
			sets := map[string]depsolvednf.DepsolveResult{}
			if tc.bootstrap {
				build = NewBootstrap(&mf, nil)
				sets[build.Name()] = depsolvednf.DepsolveResult{}
			}
			hasBuild := false
			for _, pipeline := range tc.pipelines {
				hasBuild = hasBuild || pipeline.build
			}
			if !hasBuild {
				build = NewContentTestBuild(&mf, nil, nil, nil)
			}
			for _, pipeline := range tc.pipelines {
				name := pipeline.name
				if pipeline.build {
					build = NewContentTestBuild(&mf, nil, nil, nil)
					name = build.Name()
				} else {
					NewContentTest(name, build, nil, nil, nil)
				}
				if !pipeline.solved {
					continue
				}
				result := depsolvednf.DepsolveResult{}
				for _, names := range pipeline.transactions {
					var packages rpmmd.PackageList
					for _, name := range names {
						packages = append(packages, rpmmd.Package{
							Name:    name,
							Version: "1",
							Release: "1",
							Arch:    "x86_64",
							Checksum: rpmmd.Checksum{
								Type:  "sha256",
								Value: strings.Repeat("a", 64),
							},
						})
					}
					result.Transactions = append(result.Transactions, packages)
				}
				sets[name] = result
			}

			entries, err := mf.SBOM(sets, creator)
			require.NoError(t, err)
			require.Len(t, entries, len(tc.want))
			for i, want := range tc.want {
				assert.Equal(t, want.pipeline, entries[i].Pipeline)
				assert.Equal(t, want.kind, entries[i].Kind)
				var got []string
				for _, node := range entries[i].Document.GetNodeList().GetNodes() {
					got = append(got, node.GetName())
				}
				assert.Equal(t, want.packages, got)
			}
		})
	}
}
