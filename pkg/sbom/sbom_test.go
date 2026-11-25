package sbom_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	pb "github.com/protobom/protobom/pkg/sbom"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/osbuild/image-builder/pkg/sbom"
)

var testInputs = sbom.Inputs{
	Creator: sbom.Creator{Tool: sbom.ToolInfo{Name: "image-builder", Version: "1.2.3"}},
}

type spdxChecksum struct {
	Algorithm     string `json:"algorithm"`
	ChecksumValue string `json:"checksumValue"`
}

type spdxExternalRef struct {
	Category string `json:"referenceCategory"`
	Type     string `json:"referenceType"`
	Locator  string `json:"referenceLocator"`
}

type spdxPackage struct {
	DownloadLocation string            `json:"downloadLocation"`
	FilesAnalyzed    bool              `json:"filesAnalyzed"`
	SPDXID           string            `json:"SPDXID"`
	Name             string            `json:"name"`
	VersionInfo      string            `json:"versionInfo"`
	PackageFileName  string            `json:"packageFileName"`
	Supplier         string            `json:"supplier"`
	Homepage         string            `json:"homepage"`
	LicenseDeclared  string            `json:"licenseDeclared"`
	LicenseComments  string            `json:"licenseComments"`
	Copyright        string            `json:"copyrightText"`
	Purpose          string            `json:"primaryPackagePurpose"`
	SourceInfo       string            `json:"sourceInfo"`
	Summary          string            `json:"summary"`
	Description      string            `json:"description"`
	BuiltDate        string            `json:"builtDate"`
	Checksums        []spdxChecksum    `json:"checksums"`
	ExternalRefs     []spdxExternalRef `json:"externalRefs"`
}

type spdxRelationship struct {
	Element string `json:"spdxElementId"`
	Related string `json:"relatedSpdxElement"`
	Type    string `json:"relationshipType"`
}

type spdxExtracted struct {
	LicenseID     string `json:"licenseId"`
	ExtractedText string `json:"extractedText"`
}

type spdxDoc struct {
	SPDXID            string `json:"SPDXID"`
	DataLicense       string `json:"dataLicense"`
	SPDXVersion       string `json:"spdxVersion"`
	Name              string `json:"name"`
	DocumentNamespace string `json:"documentNamespace"`
	CreationInfo      struct {
		LicenseListVersion string   `json:"licenseListVersion"`
		Creators           []string `json:"creators"`
		Created            string   `json:"created"`
	} `json:"creationInfo"`
	Packages      []spdxPackage      `json:"packages"`
	Extracted     []spdxExtracted    `json:"hasExtractedLicensingInfos"`
	Relationships []spdxRelationship `json:"relationships"`
}

func writeSPDX(t *testing.T, doc *pb.Document) spdxDoc {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, sbom.Write(&buf, doc))
	var out spdxDoc
	require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
	assert.NotContains(t, buf.String(), "protobom")
	assert.NotContains(t, buf.String(), "licenseListVersion")
	assert.NotContains(t, buf.String(), "licenseConcluded")
	assert.NotContains(t, buf.String(), "copyrightText")
	assert.NotContains(t, buf.String(), "packageFileName")
	return out
}

func packageNamed(t *testing.T, doc spdxDoc, name string) spdxPackage {
	t.Helper()
	for _, p := range doc.Packages {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("package %q not in document", name)
	return spdxPackage{}
}

func licenseRef(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "LicenseRef-" + hex.EncodeToString(sum[:])
}

func identityPURL(p rpmmd.Package) string {
	ns := ""
	if p.Vendor != "" {
		ns = strings.ReplaceAll(strings.ToLower(p.Vendor), " ", "%20") + "/"
		ns = strings.ReplaceAll(ns, ",", "%2C")
	}
	purl := fmt.Sprintf("pkg:rpm/%s%s@%s-%s?arch=%s", ns, p.Name, p.Version, p.Release, p.Arch)
	if p.Epoch != 0 {
		purl += fmt.Sprintf("&epoch=%d", p.Epoch)
	}
	return purl
}

func spdxID(p rpmmd.Package) string {
	return "SPDXRef-" + uuid.NewMD5(uuid.NameSpaceURL, []byte(identityPURL(p))).String()
}

func bashRPM() rpmmd.Package {
	return rpmmd.Package{
		Name:    "bash",
		Version: "5.2.26",
		Release: "3.fc40",
		Arch:    "x86_64",
		Vendor:  "Fedora Project",
		URL:     "https://www.gnu.org/software/bash/",
		Provides: rpmmd.RelDepList{{
			Name: "bash",
		}},
		Checksum: rpmmd.Checksum{
			Type:  "sha256",
			Value: strings.Repeat("a", 64),
		},
		RemoteLocations: []string{"https://mirror.example.test/bash.rpm"},
		Location:        "bash.rpm",
		License:         "MIT",
		Summary:         "bash summary",
		Description:     "bash description",
	}
}

func TestOSBuildSPDXParity(t *testing.T) {
	bash := bashRPM()
	bash.SourceRpm = "bash-5.2.26-3.fc40.src.rpm"
	bash.BuildTime = time.Date(2024, 10, 3, 11, 25, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	bash.Requires = rpmmd.RelDepList{
		{
			Name: "bash",
		},
		{
			Name:         "coreutils",
			Relationship: ">=",
			Version:      "8",
		},
		{
			Name: "missing",
		},
		{
			Name:         "coreutils",
			Relationship: " if ",
			Version:      "absent",
		},
	}
	bash.Recommends = rpmmd.RelDepList{
		{
			Name: "less",
		},
	}
	bash.Suggests = rpmmd.RelDepList{
		{
			Name: "coreutils",
		},
	}
	coreutils := rpmmd.Package{
		Name:    "coreutils",
		Epoch:   1,
		Version: "9.4",
		Release: "1.fc40",
		Arch:    "x86_64",
		Vendor:  "Fedora Project",
		License: "MIT AND Apache-2.0",
		Provides: rpmmd.RelDepList{
			{
				Name: "coreutils",
			},
		},
		Checksum: rpmmd.Checksum{
			Type:  "sha256",
			Value: strings.Repeat("b", 64),
		},
		RemoteLocations: []string{
			"https://user:pass@mirror.example.test/coreutils.rpm",
		},
		Location: "coreutils.rpm",
	}
	passed := rpmmd.Package{
		Name:    "public-domain",
		Version: "1",
		Release: "1",
		Arch:    "noarch",
		License: "LicenseRef-Fedora-Public-Domain",
		Provides: rpmmd.RelDepList{
			{
				Name: "public-domain",
			},
		},
		Checksum: rpmmd.Checksum{
			Type:  "sha256",
			Value: strings.Repeat("c", 64),
		},
	}
	for _, tc := range []struct {
		name     string
		packages []rpmmd.Package
		want     spdxDoc
	}{
		{
			name: "resolved rpms",
			packages: []rpmmd.Package{
				bash,
				coreutils,
				passed,
			},
			want: spdxDoc{
				SPDXID:      "SPDXRef-DOCUMENT",
				DataLicense: "CC0-1.0",
				SPDXVersion: "SPDX-2.3",
				Name:        "sbom-by-image-builder-1.2.3",
				CreationInfo: struct {
					LicenseListVersion string   `json:"licenseListVersion"`
					Creators           []string `json:"creators"`
					Created            string   `json:"created"`
				}{
					Creators: []string{
						"Tool: image-builder-1.2.3",
					},
				},
				Packages: []spdxPackage{
					{
						SPDXID:           spdxID(bash),
						Name:             "bash",
						VersionInfo:      "5.2.26",
						DownloadLocation: "https://mirror.example.test/bash.rpm",
						Homepage:         "https://www.gnu.org/software/bash/",
						LicenseDeclared:  licenseRef("MIT"),
						SourceInfo:       "Source RPM: " + bash.SourceRpm,
						Summary:          bash.Summary,
						Description:      bash.Description,
						BuiltDate:        "2024-10-03T09:25:00Z",
						Checksums: []spdxChecksum{
							{
								Algorithm:     "SHA256",
								ChecksumValue: bash.Checksum.Value,
							},
						},
						ExternalRefs: []spdxExternalRef{
							{
								Category: "PACKAGE-MANAGER",
								Type:     "purl",
								Locator:  identityPURL(bash) + "&repository_url=https://mirror.example.test",
							},
						},
					},
					{
						SPDXID:           spdxID(coreutils),
						Name:             "coreutils",
						VersionInfo:      "9.4",
						DownloadLocation: "https://user:pass@mirror.example.test/coreutils.rpm",
						LicenseDeclared:  licenseRef(coreutils.License),
						Checksums: []spdxChecksum{
							{
								Algorithm:     "SHA256",
								ChecksumValue: coreutils.Checksum.Value,
							},
						},
						ExternalRefs: []spdxExternalRef{
							{
								Category: "PACKAGE-MANAGER",
								Type:     "purl",
								Locator:  identityPURL(coreutils) + "&repository_url=https://user:pass%40mirror.example.test",
							},
						},
					},
					{
						SPDXID:           spdxID(passed),
						Name:             "public-domain",
						VersionInfo:      "1",
						DownloadLocation: "NOASSERTION",
						LicenseDeclared:  "LicenseRef-Fedora-Public-Domain",
						Checksums: []spdxChecksum{
							{
								Algorithm:     "SHA256",
								ChecksumValue: passed.Checksum.Value,
							},
						},
						ExternalRefs: []spdxExternalRef{
							{
								Category: "PACKAGE-MANAGER",
								Type:     "purl",
								Locator:  identityPURL(passed),
							},
						},
					},
				},
				Extracted: []spdxExtracted{
					{
						LicenseID:     licenseRef("MIT"),
						ExtractedText: "MIT",
					},
					{
						LicenseID:     licenseRef(coreutils.License),
						ExtractedText: coreutils.License,
					},
				},
				Relationships: []spdxRelationship{
					{
						Element: "SPDXRef-DOCUMENT",
						Related: spdxID(bash),
						Type:    "DESCRIBES",
					},
					{
						Element: spdxID(bash),
						Related: spdxID(coreutils),
						Type:    "DEPENDS_ON",
					},
					{
						Element: spdxID(bash),
						Related: spdxID(bash),
						Type:    "DEPENDS_ON",
					},
					{
						Element: spdxID(coreutils),
						Related: spdxID(bash),
						Type:    "OPTIONAL_DEPENDENCY_OF",
					},
					{
						Element: "SPDXRef-DOCUMENT",
						Related: spdxID(coreutils),
						Type:    "DESCRIBES",
					},
					{
						Element: "SPDXRef-DOCUMENT",
						Related: spdxID(passed),
						Type:    "DESCRIBES",
					},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sbom.Generate(sbom.Inputs{Creator: testInputs.Creator, Packages: tc.packages})
			require.NoError(t, err)
			out := writeSPDX(t, doc)
			prefix := "https://osbuild.org/spdxdocs/sbom-by-image-builder-1.2.3-"
			require.True(t, strings.HasPrefix(out.DocumentNamespace, prefix))
			_, err = uuid.Parse(strings.TrimPrefix(out.DocumentNamespace, prefix))
			require.NoError(t, err)
			_, err = time.Parse(time.RFC3339, out.CreationInfo.Created)
			require.NoError(t, err)
			want := tc.want
			want.DocumentNamespace = out.DocumentNamespace
			want.CreationInfo.Created = out.CreationInfo.Created
			assert.Equal(t, want, out)
			var wire bytes.Buffer
			require.NoError(t, sbom.WriteProto(&wire, doc))
			restored, err := sbom.ReadProto(&wire)
			require.NoError(t, err)
			restoredOut := writeSPDX(t, restored)
			restoredOut.DocumentNamespace = out.DocumentNamespace
			assert.Equal(t, out, restoredOut)
		})
	}
}

func TestGenerateDescribesContent(t *testing.T) {
	doc, err := sbom.Generate(sbom.Inputs{
		Creator: testInputs.Creator,
		Packages: []rpmmd.Package{
			bashRPM(),
		},
	})
	require.NoError(t, err)
	assert.Empty(t, doc.GetNodeList().GetRootElements())
	assert.Empty(t, doc.GetMetadata().GetName())
	assert.Empty(t, doc.GetMetadata().GetId())

	before := proto.Clone(doc).(*pb.Document)
	first := writeSPDX(t, doc)
	second := writeSPDX(t, doc)
	assert.True(t, proto.Equal(before, doc))
	first.DocumentNamespace = ""
	second.DocumentNamespace = ""
	assert.Equal(t, first, second)
}

func TestSPDXDocumentNamespaceIsUnique(t *testing.T) {
	first, err := sbom.Generate(testInputs)
	require.NoError(t, err)
	second, err := sbom.Generate(testInputs)
	require.NoError(t, err)
	assert.NotEqual(t, writeSPDX(t, first).DocumentNamespace, writeSPDX(t, second).DocumentNamespace)
}

func TestSPDXRPMChecksumAlgorithm(t *testing.T) {
	for _, tt := range []struct {
		typ    string
		length int
	}{
		{
			typ:    "md5",
			length: 32,
		},
		{
			typ:    "sha1",
			length: 40,
		},
		{
			typ:    "sha224",
			length: 56,
		},
		{
			typ:    "sha256",
			length: 64,
		},
		{
			typ:    "sha384",
			length: 96,
		},
		{
			typ:    "sha512",
			length: 128,
		},
	} {
		t.Run(tt.typ, func(t *testing.T) {
			p := bashRPM()
			p.Checksum = rpmmd.Checksum{
				Type:  tt.typ,
				Value: strings.Repeat("b", tt.length),
			}
			doc, err := sbom.Generate(sbom.Inputs{Creator: testInputs.Creator, Packages: []rpmmd.Package{p}})
			require.NoError(t, err)
			assert.Equal(t, []spdxChecksum{
				{
					Algorithm:     strings.ToUpper(tt.typ),
					ChecksumValue: p.Checksum.Value,
				},
			}, packageNamed(t, writeSPDX(t, doc), p.Name).Checksums)
		})
	}
}

func TestSPDXRPMChecksumValue(t *testing.T) {
	p := bashRPM()
	p.Checksum = rpmmd.Checksum{
		Type:  "sha256",
		Value: strings.ToUpper(strings.Repeat("ab", 32)),
	}
	doc, err := sbom.Generate(sbom.Inputs{Creator: testInputs.Creator, Packages: []rpmmd.Package{p}})
	require.NoError(t, err)
	assert.Equal(t, []spdxChecksum{
		{
			Algorithm:     "SHA256",
			ChecksumValue: strings.ToLower(p.Checksum.Value),
		},
	}, packageNamed(t, writeSPDX(t, doc), p.Name).Checksums)
}

func TestSPDXRPMChecksumIsOmittedWhenUnusable(t *testing.T) {
	for _, tt := range []struct {
		name  string
		check rpmmd.Checksum
	}{
		{
			name:  "missing",
			check: rpmmd.Checksum{},
		},
		{
			name: "unknown algorithm",
			check: rpmmd.Checksum{
				Type:  "sha3-256",
				Value: strings.Repeat("a", 64),
			},
		},
		{
			name: "invalid hex",
			check: rpmmd.Checksum{
				Type:  "sha256",
				Value: strings.Repeat("z", 64),
			},
		},
		{
			name: "wrong length",
			check: rpmmd.Checksum{
				Type:  "sha256",
				Value: "aa",
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := bashRPM()
			p.Checksum = tt.check
			doc, err := sbom.Generate(sbom.Inputs{Creator: testInputs.Creator, Packages: []rpmmd.Package{p}})
			require.NoError(t, err)
			assert.Empty(t, packageNamed(t, writeSPDX(t, doc), p.Name).Checksums)
		})
	}
}

func TestGenerateAcceptsIncompletePackage(t *testing.T) {
	p := bashRPM()
	p.Name = ""
	p.Version = ""
	p.Release = ""
	p.Arch = ""
	doc, err := sbom.Generate(sbom.Inputs{
		Creator:  testInputs.Creator,
		Packages: []rpmmd.Package{p},
	})
	require.NoError(t, err)
	require.Len(t, doc.GetNodeList().GetNodes(), 1)
	written := writeSPDX(t, doc)
	require.Len(t, written.Packages, 1)
	assert.Empty(t, written.Packages[0].Name)
}

func TestDocumentWritePreservesPURLAmpersand(t *testing.T) {
	doc, err := sbom.Generate(sbom.Inputs{
		Creator:  testInputs.Creator,
		Packages: []rpmmd.Package{bashRPM()},
	})
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, sbom.Write(&buf, doc))
	assert.Contains(t, buf.String(), "?arch=x86_64&repository_url=https://mirror.example.test")
	assert.NotContains(t, buf.String(), `\u0026`)
}

type errorWriter struct{ err error }

func (w errorWriter) Write([]byte) (int, error) { return 0, w.err }

func TestDocumentWriteErrors(t *testing.T) {
	doc, err := sbom.Generate(testInputs)
	require.NoError(t, err)
	writeErr := errors.New("writer failed")
	assert.ErrorIs(t, sbom.Write(errorWriter{writeErr}, doc), writeErr)
}
