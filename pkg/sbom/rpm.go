package sbom

import (
	"encoding/hex"
	"strings"

	"github.com/osbuild/image-builder/pkg/rpmmd"
	pb "github.com/protobom/protobom/pkg/sbom"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func rpmNodes(packages []rpmmd.Package) []*pb.Node {
	nodes := make([]*pb.Node, 0, len(packages))
	index := map[string]int{}
	for _, p := range packages {
		node := rpmNode(p)
		if i, ok := index[p.Name]; ok {
			nodes[i] = node
			continue
		}
		index[p.Name] = len(nodes)
		nodes = append(nodes, node)
	}
	return nodes
}

func rpmNode(p rpmmd.Package) *pb.Node {
	node := &pb.Node{
		Id:          rpmID(p),
		Type:        pb.Node_PACKAGE,
		Name:        p.Name,
		Version:     p.Version,
		UrlHome:     p.URL,
		Summary:     p.Summary,
		Description: p.Description,
		Hashes:      packageHashes(p),
		Identifiers: map[int32]string{
			int32(pb.SoftwareIdentifierType_PURL): rpmPURL(p),
		},
	}
	if p.License != "" {
		node.Licenses = []string{p.License}
	}
	if p.SourceRpm != "" {
		node.SourceInfo = "Source RPM: " + p.SourceRpm
	}
	if !p.BuildTime.IsZero() {
		node.BuildDate = timestamppb.New(p.BuildTime)
	}
	if len(p.RemoteLocations) > 0 {
		node.UrlDownload = p.RemoteLocations[0]
	}
	return node
}

func packageHashes(p rpmmd.Package) map[int32]string {
	if p.Checksum.Value == "" || p.Checksum.Type == "" {
		return nil
	}
	algo, ok := hashAlgorithm(p.Checksum.Type)
	if !ok {
		return nil
	}
	size := map[pb.HashAlgorithm]int{
		pb.HashAlgorithm_MD5:    16,
		pb.HashAlgorithm_SHA1:   20,
		pb.HashAlgorithm_SHA224: 28,
		pb.HashAlgorithm_SHA256: 32,
		pb.HashAlgorithm_SHA384: 48,
		pb.HashAlgorithm_SHA512: 64,
	}[algo]
	value := strings.ToLower(p.Checksum.Value)
	digest, err := hex.DecodeString(value)
	if err != nil || len(digest) != size {
		return nil
	}
	return map[int32]string{int32(algo): value}
}

func hashAlgorithm(typ string) (pb.HashAlgorithm, bool) {
	switch strings.ToLower(typ) {
	case "md5":
		return pb.HashAlgorithm_MD5, true
	case "sha1":
		return pb.HashAlgorithm_SHA1, true
	case "sha224":
		return pb.HashAlgorithm_SHA224, true
	case "sha256":
		return pb.HashAlgorithm_SHA256, true
	case "sha384":
		return pb.HashAlgorithm_SHA384, true
	case "sha512":
		return pb.HashAlgorithm_SHA512, true
	default:
		return pb.HashAlgorithm_UNKNOWN, false
	}
}
