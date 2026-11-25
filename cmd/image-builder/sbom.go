package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	pb "github.com/protobom/protobom/pkg/sbom"

	"github.com/osbuild/image-builder/pkg/imagefilter"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/sbom"
)

// writeSBOMsForImage resolves the image output paths only when there are SBOMs to write.
func writeSBOMsForImage(rawOutputDir string, img *imagefilter.Result, basenameOverride string, entries []manifest.SBOMEntry) error {
	if len(entries) == 0 {
		return nil
	}
	outputDir, err := resolveOutputDir(rawOutputDir, img)
	if err != nil {
		return err
	}
	basename, err := basenameFor(img, basenameOverride)
	if err != nil {
		return err
	}
	return writeSBOMs(outputDir, basename, entries)
}

func writeSBOMs(outputDir, basename string, entries []manifest.SBOMEntry) error {
	for _, entry := range entries {
		purpose, err := sbomPurpose(entry.Kind)
		if err != nil {
			return err
		}
		if err := writeSBOM(outputDir, basename+"."+purpose+"-"+entry.Pipeline, entry.Document); err != nil {
			return fmt.Errorf("writing %s SBOM for %q: %w", purpose, entry.Pipeline, err)
		}
	}
	return nil
}

func sbomPurpose(kind manifest.SBOMKind) (string, error) {
	switch kind {
	case manifest.SBOMKindPayload:
		return "image", nil
	case manifest.SBOMKindBuild:
		return "buildroot", nil
	default:
		return "", fmt.Errorf("unknown SBOM kind %q", kind)
	}
}

func writeSBOM(outputDir, basename string, doc *pb.Document) error {
	var buf bytes.Buffer
	if err := sbom.Write(&buf, doc); err != nil {
		return err
	}
	return fileWriter(outputDir, basename+".spdx.json", &buf)
}

type sbomRef struct {
	// Kind is how the pipeline is classified.
	Kind manifest.SBOMKind `json:"kind"`
	// Pipeline names the depsolved pipeline.
	Pipeline string `json:"pipeline"`
}

func sbomProtoName(info sbomRef) (string, error) {
	purpose, err := sbomPurpose(info.Kind)
	if err != nil {
		return "", err
	}
	return "sbom." + purpose + "-" + info.Pipeline + ".pb", nil
}

func writeTaskSBOMs(workdir string, entries []manifest.SBOMEntry) ([]sbomRef, error) {
	var saved []sbomRef
	for _, entry := range entries {
		info := sbomRef{Kind: entry.Kind, Pipeline: entry.Pipeline}
		var buf bytes.Buffer
		if err := sbom.WriteProto(&buf, entry.Document); err != nil {
			return nil, fmt.Errorf("encoding task SBOM: %w", err)
		}
		name, err := sbomProtoName(info)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(workdir, name)
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			return nil, fmt.Errorf("writing task SBOM %q: %w", path, err)
		}
		saved = append(saved, info)
	}
	return saved, nil
}

func readTaskSBOMs(workdir string, saved []sbomRef) ([]manifest.SBOMEntry, error) {
	entries := make([]manifest.SBOMEntry, 0, len(saved))
	for _, info := range saved {
		name, err := sbomProtoName(info)
		if err != nil {
			return nil, err
		}
		path := filepath.Join(workdir, name)
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("opening task SBOM %q: %w", path, err)
		}
		doc, err := sbom.ReadProto(f)
		f.Close()
		if err != nil {
			return nil, fmt.Errorf("decoding task SBOM %q: %w", path, err)
		}
		entries = append(entries, manifest.SBOMEntry{
			Pipeline: info.Pipeline,
			Kind:     info.Kind,
			Document: doc,
		})
	}
	return entries, nil
}
