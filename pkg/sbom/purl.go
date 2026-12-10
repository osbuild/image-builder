package sbom

import (
	"strconv"
	"strings"

	"github.com/osbuild/image-builder/pkg/rpmmd"
)

func rpmPURL(p rpmmd.Package) string {
	return rpmPURLWithRepo(p, true)
}

func rpmIdentityPURL(p rpmmd.Package) string {
	return rpmPURLWithRepo(p, false)
}

func rpmPURLWithRepo(p rpmmd.Package, withRepo bool) string {
	ns := ""
	if p.Vendor != "" {
		ns = pythonQuote(strings.ToLower(p.Vendor), "/") + "/"
	}
	purl := "pkg:rpm/" + ns + p.Name + "@" + p.Version + "-" + p.Release + "?arch=" + p.Arch
	if p.Epoch != 0 {
		purl += "&epoch=" + strconv.FormatUint(uint64(p.Epoch), 10)
	}
	if withRepo {
		if repo := repositoryURL(p); repo != "" {
			purl += "&repository_url=" + pythonQuote(repo, "/:=")
		}
	}
	return purl
}

func repositoryURL(p rpmmd.Package) string {
	if len(p.RemoteLocations) > 0 {
		remote := p.RemoteLocations[0]
		suffix := "/" + p.Location
		if len(remote) >= len(suffix) {
			return remote[:len(remote)-len(suffix)]
		}
		return remote
	}
	if p.Repo == nil {
		return ""
	}
	if len(p.Repo.BaseURLs) > 0 {
		return p.Repo.BaseURLs[0]
	}
	if p.Repo.Metalink != "" {
		return p.Repo.Metalink
	}
	return p.Repo.MirrorList
}

func pythonQuote(raw, safe string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || strings.ContainsRune("-._~", rune(c)) || strings.ContainsRune(safe, rune(c)) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}
