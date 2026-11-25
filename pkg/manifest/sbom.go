package manifest

import (
	"fmt"

	pb "github.com/protobom/protobom/pkg/sbom"

	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/sbom"
)

// SBOMKind classifies a depsolved pipeline.
type SBOMKind string

const (
	// SBOMKindPayload is a pipeline that is not a build pipeline.
	SBOMKindPayload SBOMKind = "payload"
	// SBOMKindBuild is a build pipeline.
	SBOMKindBuild SBOMKind = "build"
)

// SBOMEntry is the SBOM for one depsolved pipeline.
type SBOMEntry struct {
	// Pipeline is the pipeline name.
	Pipeline string
	// Kind classifies the pipeline.
	Kind SBOMKind
	// Document is the generated SBOM.
	Document *pb.Document
}

// SBOM returns one document per depsolved pipeline, in manifest pipeline order.
// Pipelines without a depsolve result are omitted. Kind follows PayloadPipelines and BuildPipelines.
func (m Manifest) SBOM(sets map[string]depsolvednf.DepsolveResult, creator sbom.Creator) ([]SBOMEntry, error) {
	buildNames := map[string]bool{}
	for _, name := range m.BuildPipelines() {
		buildNames[name] = true
	}
	var entries []SBOMEntry
	for _, p := range m.pipelines {
		name := p.Name()
		result, solved := sets[name]
		if !solved {
			continue
		}
		doc, err := sbom.Generate(sbom.Inputs{
			Creator:  creator,
			Packages: result.Transactions.AllPackages(),
		})
		if err != nil {
			return nil, fmt.Errorf("SBOM for %q: %w", name, err)
		}
		kind := SBOMKindPayload
		if buildNames[name] {
			kind = SBOMKindBuild
		}
		entries = append(entries, SBOMEntry{
			Pipeline: name,
			Kind:     kind,
			Document: doc,
		})
	}
	return entries, nil
}
