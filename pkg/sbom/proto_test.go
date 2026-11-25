package sbom_test

import (
	"bytes"
	"strings"
	"testing"

	pb "github.com/protobom/protobom/pkg/sbom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/osbuild/image-builder/pkg/sbom"
)

func TestDocumentProtoRoundTrip(t *testing.T) {
	rpm := rpmmd.Package{
		Name:    "bash",
		Version: "5.2.26",
		Release: "3.fc40",
		Arch:    "x86_64",
		Checksum: rpmmd.Checksum{
			Type:  "sha256",
			Value: strings.Repeat("a", 64),
		},
	}
	in := sbom.Inputs{
		Creator:  sbom.Creator{Tool: sbom.ToolInfo{Name: "image-builder", Version: "1.2.3"}},
		Packages: []rpmmd.Package{rpm},
	}
	doc, err := sbom.Generate(in)
	require.NoError(t, err)
	before := writeSPDX(t, doc)

	roundTrip := func(doc *pb.Document) *pb.Document {
		t.Helper()
		var buf bytes.Buffer
		require.NoError(t, sbom.WriteProto(&buf, doc))
		restored, err := sbom.ReadProto(&buf)
		require.NoError(t, err)
		return restored
	}

	restored := roundTrip(doc)
	assert.Equal(t, withoutNamespace(before), withoutNamespace(writeSPDX(t, restored)))
	assert.Equal(t, withoutNamespace(before), withoutNamespace(writeSPDX(t, roundTrip(restored))))
}

func withoutNamespace(doc spdxDoc) spdxDoc {
	doc.DocumentNamespace = ""
	return doc
}

func TestReadProtoRejectsMalformedDocument(t *testing.T) {
	t.Run("invalid wire format", func(t *testing.T) {
		doc, err := sbom.ReadProto(bytes.NewReader([]byte{0x0a, 0x02, 0xff}))
		require.Error(t, err)
		assert.Nil(t, doc)
	})

	for _, tc := range []struct {
		name  string
		graph *pb.Document
	}{
		{"empty message", &pb.Document{}},
		{"missing document identity", &pb.Document{
			NodeList: &pb.NodeList{RootElements: []string{"root"}, Nodes: []*pb.Node{{Id: "root"}}},
		}},
		{"dangling edge", &pb.Document{
			Metadata: &pb.Metadata{Id: "https://example.test/sbom"},
			NodeList: &pb.NodeList{
				Nodes: []*pb.Node{{
					Id: "pkg",
				}},
				Edges: []*pb.Edge{{
					From: "pkg",
					To:   []string{"missing"},
				}},
			},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := proto.Marshal(tc.graph)
			require.NoError(t, err)
			doc, err := sbom.ReadProto(bytes.NewReader(encoded))
			require.Error(t, err)
			assert.Nil(t, doc)
		})
	}
}

func TestReadProtoAcceptsRootlessDocument(t *testing.T) {
	encoded, err := proto.Marshal(&pb.Document{
		Metadata: &pb.Metadata{},
		NodeList: &pb.NodeList{Nodes: []*pb.Node{{
			Id: "pkg",
		}}},
	})
	require.NoError(t, err)
	doc, err := sbom.ReadProto(bytes.NewReader(encoded))
	require.NoError(t, err)
	require.Empty(t, doc.GetNodeList().GetRootElements())
	require.Len(t, doc.GetNodeList().GetNodes(), 1)
}
