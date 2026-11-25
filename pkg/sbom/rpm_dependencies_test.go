package sbom

import (
	"testing"

	pb "github.com/protobom/protobom/pkg/sbom"
	"github.com/stretchr/testify/require"

	"github.com/osbuild/image-builder/pkg/rpmmd"
)

func TestRPMRequirementProviders(t *testing.T) {
	provider := rpmmd.Package{
		Name:    "tool",
		Version: "1.10",
		Release: "9",
		Arch:    "x86_64",
		Provides: rpmmd.RelDepList{
			{Name: "api", Relationship: "=", Version: "1:1.10-9"},
			{Name: "tool", Relationship: "=", Version: "1.10-9"},
		},
		Files: []string{"/usr/bin/tool"},
	}
	alternative := rpmmd.Package{
		Name:     "alternative",
		Provides: rpmmd.RelDepList{{Name: "api", Relationship: "=", Version: "1:1.10"}},
	}
	for _, tc := range []struct {
		name string
		req  rpmmd.RelDep
		want []string
	}{
		{
			name: "capability name matches every provider",
			req:  rpmmd.RelDep{Name: "api", Relationship: ">=", Version: "1:1.2"},
			want: []string{"tool", "alternative"},
		},
		{
			name: "requirement version is ignored",
			req:  rpmmd.RelDep{Name: "api", Relationship: ">", Version: "2:1"},
			want: []string{"tool", "alternative"},
		},
		{
			name: "requirement release is ignored",
			req:  rpmmd.RelDep{Name: "tool", Relationship: "=", Version: "1.10"},
			want: []string{"tool"},
		},
		{
			name: "overlapping and release-less provides",
			req:  rpmmd.RelDep{Name: "api", Relationship: "=", Version: "1:1.10-9"},
			want: []string{"tool", "alternative"},
		},
		{
			name: "file",
			req:  rpmmd.RelDep{Name: "/usr/bin/tool"},
			want: []string{"tool"},
		},
		{
			name: "multiple providers",
			req:  rpmmd.RelDep{Name: "api"},
			want: []string{"tool", "alternative"},
		},
		{
			name: "self",
			req:  rpmmd.RelDep{Name: "consumer"},
			want: []string{"consumer"},
		},
		{
			name: "not installed",
			req:  rpmmd.RelDep{Name: "missing"},
		},
		{
			name: "unmatched rich dependency",
			req:  rpmmd.RelDep{Name: "(tool or alternative)"},
		},
		{
			name: "conditional dependency with installed package",
			req:  rpmmd.RelDep{Name: "api", Relationship: " if ", Version: "tool"},
			want: []string{"tool", "alternative"},
		},
		{
			name: "conditional dependency with missing package",
			req:  rpmmd.RelDep{Name: "api", Relationship: " if ", Version: "missing"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			consumer := rpmmd.Package{
				Name:     "consumer",
				Provides: rpmmd.RelDepList{{Name: "consumer"}},
				Requires: rpmmd.RelDepList{tc.req},
			}
			packages := []rpmmd.Package{provider, alternative, consumer}
			names := map[string]string{}
			for _, p := range packages {
				names[rpmID(p)] = p.Name
			}
			edges := rpmEdges(packages)
			if len(tc.want) == 0 {
				require.Empty(t, edges)
				return
			}
			require.Len(t, edges, 1)
			require.Equal(t, pb.Edge_dependsOn, edges[0].Type)
			require.Equal(t, "consumer", names[edges[0].From])
			var got []string
			for _, id := range edges[0].To {
				got = append(got, names[id])
			}
			require.ElementsMatch(t, tc.want, got)
		})
	}
}
