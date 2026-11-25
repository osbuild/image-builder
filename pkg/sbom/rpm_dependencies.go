package sbom

import (
	"maps"
	"slices"
	"strings"

	pb "github.com/protobom/protobom/pkg/sbom"

	"github.com/osbuild/image-builder/pkg/rpmmd"
)

func rpmEdges(packages []rpmmd.Package) []*pb.Edge {
	byName := map[string]*rpmmd.Package{}
	order := []string{}
	// Like osbuild, a later package with the same name (for example another
	// kernel version) replaces an earlier one, keeping the position where the
	// name first appeared.
	for i := range packages {
		p := &packages[i]
		if _, seen := byName[p.Name]; !seen {
			order = append(order, p.Name)
		}
		byName[p.Name] = p
	}
	providers := map[string][]string{}
	for _, name := range order {
		p := byName[name]
		id := rpmID(*p)
		for _, cap := range p.Provides {
			providers[cap.Name] = append(providers[cap.Name], id)
		}
		for _, file := range p.Files {
			providers[file] = append(providers[file], id)
		}
	}
	var edges []*pb.Edge
	for _, name := range order {
		p := byName[name]
		id := rpmID(*p)
		var requires, optional []string
		for _, req := range p.Requires {
			// For a conditional requirement such as "(foo if bar)", the solver reports
			// Name "foo", Relationship " if " and Version "bar", so Version names the
			// condition package. Like osbuild, skip the requirement when that package
			// is not part of the set.
			if strings.TrimSpace(req.Relationship) == "if" && byName[req.Version] == nil {
				continue
			}
			requires = append(requires, providers[req.Name]...)
		}
		for _, soft := range slices.Concat(p.Recommends, p.Suggests) {
			optional = append(optional, providers[soft.Name]...)
		}
		if len(requires) > 0 {
			edges = append(edges, &pb.Edge{Type: pb.Edge_dependsOn, From: id, To: uniqueSorted(requires)})
		}
		for _, target := range uniqueSorted(optional) {
			edges = append(edges, &pb.Edge{Type: pb.Edge_optionalDependency, From: target, To: []string{id}})
		}
	}
	return edges
}

func uniqueSorted(ids []string) []string {
	seen := map[string]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	return slices.Sorted(maps.Keys(seen))
}
