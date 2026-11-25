package sbom

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/protobom/protobom/pkg/native"
	"github.com/protobom/protobom/pkg/native/serializers"
	pb "github.com/protobom/protobom/pkg/sbom"
	"github.com/spdx/tools-golang/spdx/v2/common"
	"github.com/spdx/tools-golang/spdx/v2/v2_3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/osbuild/image-builder/pkg/rpmmd"
)

// ToolInfo identifies the program that created an SBOM.
type ToolInfo struct {
	// Name is the name of the program that created the SBOM.
	Name string
	// Version is the program version.
	Version string
}

// Creator identifies the tool that generated the SBOM.
type Creator struct {
	// Tool identifies the program that generated the SBOM.
	Tool ToolInfo
}

// Inputs is everything Generate needs to describe one pipeline's resolved RPMs.
type Inputs struct {
	// Creator identifies the tool that generated the SBOM.
	Creator Creator
	// Packages lists the RPMs resolved for the pipeline.
	Packages []rpmmd.Package
}

// Generate describes one pipeline's resolved RPMs as a content graph.
func Generate(in Inputs) (*pb.Document, error) {
	doc := pb.NewDocument()
	doc.Metadata.Tools = []*pb.Tool{{Name: in.Creator.Tool.Name, Version: in.Creator.Tool.Version}}
	doc.Metadata.Date = timestamppb.Now()
	for _, n := range rpmNodes(in.Packages) {
		doc.NodeList.AddNode(n)
	}
	for _, edge := range rpmEdges(in.Packages) {
		doc.NodeList.AddEdge(edge)
	}
	return doc, nil
}

// WriteProto writes the protobom document.
func WriteProto(w io.Writer, doc *pb.Document) error {
	b, err := proto.Marshal(doc)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// ReadProto restores the document saved by WriteProto. It rejects documents
// that lack metadata or a node list, or whose edges refer to nonexistent nodes.
func ReadProto(r io.Reader) (*pb.Document, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	doc := new(pb.Document)
	if err := proto.Unmarshal(b, doc); err != nil {
		return nil, err
	}
	if doc.Metadata == nil || doc.NodeList == nil {
		return nil, errors.New("invalid SBOM document: missing identity")
	}
	for _, edge := range doc.NodeList.Edges {
		if edge == nil || doc.NodeList.GetNodeByID(edge.From) == nil {
			return nil, errors.New("invalid SBOM document: dangling edge")
		}
		for _, id := range edge.To {
			if doc.NodeList.GetNodeByID(id) == nil {
				return nil, errors.New("invalid SBOM document: dangling edge")
			}
		}
	}
	return doc, nil
}

// Write serializes the SBOM to w as SPDX 2.3 JSON.
func Write(w io.Writer, doc *pb.Document) error {
	spdxDoc, err := applyOSBuild(doc)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	return enc.Encode(spdxDoc)
}

func applyOSBuild(source *pb.Document) (*v2_3.Document, error) {
	presented := proto.Clone(source).(*pb.Document)
	if presented.Metadata == nil {
		presented.Metadata = &pb.Metadata{}
	}
	if presented.NodeList == nil {
		presented.NodeList = &pb.NodeList{}
	}
	name := osbuildDocumentName(presented)
	ns, err := documentNamespace(name)
	if err != nil {
		return nil, err
	}
	presented.Metadata.Name = name
	presented.Metadata.Id = ns
	presented.NodeList.RootElements = nil
	for _, node := range presented.NodeList.Nodes {
		if node.Type == pb.Node_PACKAGE {
			presented.NodeList.RootElements = append(presented.NodeList.RootElements, node.Id)
		}
	}
	raw, err := serializers.NewSPDX23().Serialize(presented, &native.SerializeOptions{}, nil)
	if err != nil {
		return nil, err
	}
	doc, ok := raw.(*v2_3.Document)
	if !ok {
		return nil, errors.New("SPDX serializer returned an unexpected document")
	}
	fixOSBuildSPDX(presented, doc)
	return doc, nil
}

func osbuildDocumentName(doc *pb.Document) string {
	tools := doc.GetMetadata().GetTools()
	if len(tools) == 0 {
		return "sbom-by-"
	}
	return "sbom-by-" + tools[0].Name + "-" + tools[0].Version
}

// fixOSBuildSPDX adjusts the SPDX output to match the SBOMs produced by osbuild
// for backwards compatibility with existing consumers. Generate builds a neutral,
// format-agnostic document.
func fixOSBuildSPDX(source *pb.Document, doc *v2_3.Document) {
	var creators []common.Creator
	for _, tool := range source.GetMetadata().GetTools() {
		name := tool.Name
		if tool.Version != "" {
			name = tool.Name + "-" + tool.Version
		}
		creators = append(creators, common.Creator{Creator: name, CreatorType: "Tool"})
	}
	doc.CreationInfo.Creators = creators
	doc.CreationInfo.LicenseListVersion = ""

	original := map[string]string{}
	for _, node := range source.GetNodeList().GetNodes() {
		if len(node.Licenses) > 0 {
			original[node.Id] = node.Licenses[0]
		}
	}
	extracted := map[string]string{}
	var extractedOrder []string
	for _, pkg := range doc.Packages {
		pkg.FilesAnalyzed = false
		pkg.IsFilesAnalyzedTagPresent = true
		pkg.PackageFileName = ""
		pkg.PackageSupplier = nil
		pkg.PackageLicenseConcluded = ""
		pkg.PackageLicenseComments = ""
		pkg.PackageCopyrightText = ""
		pkg.PrimaryPackagePurpose = ""
		text, ok := original[string(pkg.PackageSPDXIdentifier)]
		if !ok || strings.HasPrefix(text, "LicenseRef-") {
			continue
		}
		id := "LicenseRef-" + licenseDigest(text)
		pkg.PackageLicenseDeclared = id
		if _, seen := extracted[id]; !seen {
			extracted[id] = text
			extractedOrder = append(extractedOrder, id)
		}
	}
	for _, id := range extractedOrder {
		doc.OtherLicenses = append(doc.OtherLicenses, &v2_3.OtherLicense{
			LicenseIdentifier: id,
			ExtractedText:     extracted[id],
		})
	}
	doc.Relationships = osbuildRelationships(source)
}

func osbuildRelationships(source *pb.Document) []*v2_3.Relationship {
	depends := map[string][]string{}
	optional := map[string][]string{}
	for _, edge := range source.GetNodeList().GetEdges() {
		switch edge.Type {
		case pb.Edge_dependsOn:
			depends[edge.From] = append(depends[edge.From], edge.To...)
		case pb.Edge_optionalDependency:
			for _, to := range edge.To {
				optional[to] = append(optional[to], edge.From)
			}
		}
	}
	var rels []*v2_3.Relationship
	for _, id := range source.GetNodeList().GetRootElements() {
		rels = append(rels, relationship("DOCUMENT", "DESCRIBES", id))
		for _, target := range uniqueSorted(depends[id]) {
			rels = append(rels, relationship(id, "DEPENDS_ON", target))
		}
		for _, from := range uniqueSorted(optional[id]) {
			rels = append(rels, relationship(from, "OPTIONAL_DEPENDENCY_OF", id))
		}
	}
	return rels
}

func relationship(from, kind, to string) *v2_3.Relationship {
	return &v2_3.Relationship{
		RefA:         common.MakeDocElementID("", from),
		RefB:         common.MakeDocElementID("", to),
		Relationship: kind,
	}
}

// documentNamespace appends a random UUID, which SPDX 2.3 requires to be unique.
func documentNamespace(name string) (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("generating document namespace: %w", err)
	}
	return "https://osbuild.org/spdxdocs/" + name + "-" + id.String(), nil
}

func rpmID(p rpmmd.Package) string {
	return uuid.NewMD5(uuid.NameSpaceURL, []byte(rpmIdentityPURL(p))).String()
}

func licenseDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
