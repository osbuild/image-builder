package main

import (
	"fmt"
	"strings"

	"github.com/osbuild/image-builder/pkg/distro"
)

var distroGetHostDistroName = distro.GetHostDistroName

// short names for the latest stable releases of various
// distributions, needs to be kept in line
var distroAliases = map[string]string{
	"eln":     "eln-11",
	"fedora":  "fedora-45",
	"rhel-8":  "rhel-8.10",
	"rhel-9":  "rhel-9.9",
	"rhel-10": "rhel-10.3",
}

func findDistro(argDistroName, bpDistroName string) (string, error) {
	resolvedDistroName := argDistroName
	if target, ok := distroAliases[strings.TrimPrefix(argDistroName, "distro:")]; ok {
		resolvedDistroName = target
	}

	switch {
	case resolvedDistroName != "" && bpDistroName != "" && resolvedDistroName != bpDistroName:
		return "", fmt.Errorf("error selecting distro name, cmdline argument %q is different from blueprint %q", argDistroName, bpDistroName)
	case resolvedDistroName != "":
		return resolvedDistroName, nil
	case bpDistroName != "":
		return bpDistroName, nil
	}
	// nothing selected by the user, derive from host
	distroStr, err := distroGetHostDistroName()
	if err != nil {
		return "", fmt.Errorf("error deriving host distro %w", err)
	}
	fmt.Fprintf(osStderr, "No distro name specified, selecting %q based on host, use --distro to override\n", distroStr)
	return distroStr, nil
}
