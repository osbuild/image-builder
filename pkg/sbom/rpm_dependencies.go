package sbom

import (
	"maps"
	"slices"
	"strings"

	"github.com/osbuild/image-builder/pkg/rpmmd"
	pb "github.com/protobom/protobom/pkg/sbom"
)

func rpmEdges(packages []rpmmd.Package) []*pb.Edge {
	byName := map[string]*rpmmd.Package{}
	order := []string{}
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
			if strings.TrimSpace(req.Relationship) == "if" && byName[req.Version] == nil {
				continue
			}
			requires = append(requires, providers[req.Name]...)
		}
		for _, soft := range append(append([]rpmmd.RelDep{}, p.Recommends...), p.Suggests...) {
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
