package main

import (
	"fmt"
	"io/fs"
	"math/rand"
	"strings"

	"github.com/osbuild/blueprint/pkg/blueprint"

	repos "github.com/osbuild/image-builder/data/repositories"
	"github.com/osbuild/image-builder/internal/cmdutil"
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/bib/osinfo"
	"github.com/osbuild/image-builder/pkg/container"
	"github.com/osbuild/image-builder/pkg/customizations/anaconda"
	"github.com/osbuild/image-builder/pkg/customizations/kickstart"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/disk"
	bootcdistro "github.com/osbuild/image-builder/pkg/distro/bootc"
	"github.com/osbuild/image-builder/pkg/distro/defs"
	"github.com/osbuild/image-builder/pkg/image"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/olog"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/platform"
	"github.com/osbuild/image-builder/pkg/reporegistry"
	"github.com/osbuild/image-builder/pkg/rpmmd"

	"github.com/osbuild/image-builder/pkg/bootc"
)

// all possible locations for the bib's distro definitions
// ./data/defs and ./bib/data/defs are for development
// /usr/share/bootc-image-builder/defs is for the production, containerized version
var distroDefPaths = []string{
	"./data/defs",
	"./bib/data/defs",
	"/usr/share/bootc-image-builder/defs",
}

type ManifestConfig struct {
	// OCI image path (without the transport, that is always docker://)
	Imgref      string
	BuildImgref string

	// Build config
	Config *blueprint.Blueprint

	// CPU architecture of the image
	Architecture arch.Arch

	// Paths to the directory with the distro definitions
	DistroDefPaths []string

	// Extracted information about the source container image
	SourceInfo      *osinfo.Info
	BuildSourceInfo *osinfo.Info

	// RootFSType specifies the filesystem type for the root partition
	RootFSType string

	// use librepo ad the rpm downlaod backend
	UseLibrepo bool

	ImageType string
	Repos     []rpmmd.RepoConfig
}

func manifestForLegacyISO(imgref, buildImgref, rootFs, rpmCacheRoot string, config *blueprint.Blueprint, useLibrepo bool, cntArch arch.Arch, imageType string, forceRepos []string) ([]byte, error) {
	var baseCnt, buildCnt *bootc.Container
	var sourceinfo, buildSourceinfo *osinfo.Info
	if buildImgref == "" {
		// no build container: start the base container and also treat it as a
		// build container
		container, err := bootc.NewContainerWithRepos(imgref)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := container.Stop(); err != nil {
				olog.Printf("error stopping container: %v", err)
			}
		}()

		baseCnt = container
		buildCnt = container

		sourceinfo, err = osinfo.Load(container.RootFS(), "")
		if err != nil {
			return nil, err
		}
		buildSourceinfo = sourceinfo

		buildImgref = imgref
	} else {
		var err error
		// separate build container: start both, but only start the build
		// container with repos support
		baseCnt, err = bootc.NewContainer(imgref)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := baseCnt.Stop(); err != nil {
				olog.Printf("error stopping base container: %v", err)
			}
		}()

		buildCnt, err = bootc.NewContainerWithRepos(buildImgref)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err := buildCnt.Stop(); err != nil {
				olog.Printf("error stopping build container: %v", err)
			}
		}()

		sourceinfo, err = osinfo.Load(baseCnt.RootFS(), "")
		if err != nil {
			return nil, err
		}
		buildSourceinfo, err = osinfo.Load(buildCnt.RootFS(), "")
		if err != nil {
			return nil, err
		}
	}

	var rootfsType string
	if rootFs != "" {
		rootfsType = rootFs
	} else {
		bic, err := baseCnt.InstallConfiguration()
		if err != nil {
			return nil, fmt.Errorf("cannot get rootfs type for container: %w", err)
		}
		rootfsType = bic.Filesystem.Root.Type
		if rootfsType == "" {
			return nil, fmt.Errorf(`no default root filesystem type specified in container, please use "--rootfs" to set manually`)
		}
	}

	var repoConfigs []rpmmd.RepoConfig
	if len(forceRepos) > 0 {
		var err error
		repoConfigs, err = parseRepoURLs(forceRepos, "forced")
		if err != nil {
			return nil, err
		}
	}

	// This is needed just for RHEL and RHSM in most cases, but let's run it every time in case
	// the image has some non-standard dnf plugins.
	if err := buildCnt.InitDNF(); err != nil {
		return nil, err
	}
	solver, err := buildCnt.NewContainerSolver(rpmCacheRoot, cntArch, sourceinfo)
	if err != nil {
		return nil, err
	}

	manifestConfig := &ManifestConfig{
		Architecture:    cntArch,
		Config:          config,
		Imgref:          imgref,
		BuildImgref:     buildImgref,
		DistroDefPaths:  distroDefPaths,
		SourceInfo:      sourceinfo,
		BuildSourceInfo: buildSourceinfo,
		RootFSType:      rootfsType,
		UseLibrepo:      useLibrepo,
		ImageType:       imageType,
		Repos:           repoConfigs,
	}

	manifest, err := makeISOManifest(manifestConfig, solver, rpmCacheRoot)
	if err != nil {
		return nil, err
	}
	return manifest, nil
}

func makeISOManifest(c *ManifestConfig, solver *depsolvednf.Solver, cacheRoot string) (manifest.OSBuildManifest, error) {
	seed, err := cmdutil.NewRNGSeed()
	if err != nil {
		return nil, err
	}
	//nolint:gosec
	rng := rand.New(rand.NewSource(seed))

	mani, err := manifestForISO(c, rng)
	if err != nil {
		return nil, fmt.Errorf("cannot get manifest: %w", err)
	}

	// depsolve packages
	depsolvedSets := make(map[string]depsolvednf.DepsolveResult)
	pkgSetChains, err := mani.GetPackageSetChains()
	if err != nil {
		return nil, err
	}

	for name, pkgSet := range pkgSetChains {
		res, err := solver.Depsolve(pkgSet, 0)
		if err != nil {
			return nil, fmt.Errorf("cannot depsolve: %w", err)
		}
		depsolvedSets[name] = *res
	}

	// Resolve container - the normal case is that host and target
	// architecture are the same. However it is possible to build
	// cross-arch images by using qemu-user. This will run everything
	// (including the build-root) with the target arch then, it
	// is fast enough (given that it's mostly I/O and all I/O is
	// run naively via syscall translation)

	// XXX: should NewResolver() take "arch.Arch"?
	resolver := container.NewResolver(c.Architecture.String())

	containerSpecs := make(map[string][]container.Spec)
	for plName, sourceSpecs := range mani.GetContainerSourceSpecs() {
		for _, c := range sourceSpecs {
			resolver.Add(c)
		}
		specs, err := resolver.Finish()
		if err != nil {
			return nil, fmt.Errorf("cannot resolve containers: %w", err)
		}
		for _, spec := range specs {
			if spec.Arch != c.Architecture {
				return nil, fmt.Errorf("image found is for unexpected architecture %q (expected %q), if that is intentional, please make sure --target-arch matches", spec.Arch, c.Architecture)
			}
		}
		containerSpecs[plName] = specs
	}

	var opts manifest.SerializeOptions
	if c.UseLibrepo {
		opts.RpmDownloader = osbuild.RpmDownloaderLibrepo
	}
	mf, err := mani.Serialize(depsolvedSets, containerSpecs, nil, nil, &opts)
	if err != nil {
		return nil, fmt.Errorf("[ERROR] manifest serialization failed: %s", err.Error())
	}
	return mf, nil
}

func manifestForISO(c *ManifestConfig, rng *rand.Rand) (*manifest.Manifest, error) {
	if c.Imgref == "" {
		return nil, fmt.Errorf("pipeline: no base image defined")
	}

	// This gets the installer package set from the distro reported by the bootc container
	distroYAML, id, err := defs.NewDistroYAMLFrom(defs.BuiltinLoader(), c.SourceInfo)
	if err != nil {
		return nil, err
	}

	// Use the same ID_LIKE fallback for the repositories and installer packages.
	repoConfigs := c.Repos
	if repoConfigs == nil {
		repoReg, err := reporegistry.New(nil, []fs.FS{repos.FS})
		if err != nil {
			return nil, err
		}
		repoConfigs, err = repoReg.ReposByImageTypeName(id.String(), c.Architecture.String(), c.ImageType)
		if err != nil {
			return nil, err
		}
	}

	// Each distro's imagetype.yaml has a bootc-rpm-installer section used for the
	// anaconda-iso package set
	installerImgTypeName := "bootc-rpm-installer"
	imgType, ok := distroYAML.ImageTypes()[installerImgTypeName]
	if !ok {
		return nil, fmt.Errorf("cannot find image definition for %v", installerImgTypeName)
	}
	installerPkgSet, ok := imgType.PackageSets(*id, c.Architecture.String())["installer"]
	if !ok {
		return nil, fmt.Errorf("cannot find installer package set for %v", installerImgTypeName)
	}

	containerSource := container.SourceSpec{
		Source: c.Imgref,
		Name:   c.Imgref,
		Local:  true,
	}

	platform := &platform.Data{
		Arch:        c.Architecture,
		ImageFormat: platform.FORMAT_ISO,
		UEFIVendor:  c.SourceInfo.UEFIVendor,
	}
	switch c.Architecture {
	case arch.ARCH_X86_64:
		platform.BIOSPlatform = "i386-pc"
	case arch.ARCH_AARCH64:
		// aarch64 always uses UEFI, so let's enforce the vendor
		if c.SourceInfo.UEFIVendor == "" {
			return nil, fmt.Errorf("UEFI vendor must be set for aarch64 ISO")
		}
	case arch.ARCH_S390X:
		platform.ZiplSupport = true
	case arch.ARCH_PPC64LE:
		platform.BIOSPlatform = "powerpc-ieee1275"
	case arch.ARCH_RISCV64:
		// nothing special needed
	default:
		return nil, fmt.Errorf("unsupported architecture %v", c.Architecture)
	}
	filename := "install.iso"

	// The ref is not needed and will be removed from the ctor later
	// in time
	img := image.NewAnacondaContainerInstallerLegacy(platform, filename, containerSource)
	img.ContainerRemoveSignatures = true
	img.RootfsCompression = "zstd"

	if c.Architecture == arch.ARCH_X86_64 {
		img.ISOCustomizations.BootType = manifest.Grub2ISOBoot
	}

	img.InstallerCustomizations.Product = c.SourceInfo.OSRelease.Name
	img.InstallerCustomizations.OSVersion = c.SourceInfo.OSRelease.VersionID

	img.ExtraBasePackages = installerPkgSet

	if tweaks := distroYAML.GetTweaks(); tweaks != nil && tweaks.RPMKeys != nil && tweaks.RPMKeys.BinPath != "" {
		img.BuildOptions = &manifest.BuildOptions{
			RPMStageIgnoreGPGImportFailures: tweaks.RPMKeys.IgnoreBuildImportFailures,
		}
		img.InstallerCustomizations.RPMKeysBinary = tweaks.RPMKeys.BinPath
	}

	var customizations *blueprint.Customizations
	if c.Config != nil {
		customizations = c.Config.Customizations
	}

	isoCust, err := customizations.GetISO()
	if err != nil {
		return nil, err
	}

	if isoCust != nil && isoCust.VolumeID != "" {
		img.ISOCustomizations.Label = strings.ReplaceAll(isoCust.VolumeID, "$arch", c.Architecture.String())
	} else {
		img.ISOCustomizations.Label = bootcdistro.LabelForISO(&c.SourceInfo.OSRelease, c.Architecture.String())
	}
	img.InstallerCustomizations.FIPS = customizations.GetFIPS()
	img.Kickstart, err = kickstart.New(customizations)
	if err != nil {
		return nil, err
	}
	img.Kickstart.Path = osbuild.KickstartPathOSBuild
	if kopts := customizations.GetKernel(); kopts != nil && kopts.Append != "" {
		img.Kickstart.KernelOptionsAppend = append(img.Kickstart.KernelOptionsAppend, kopts.Append)
	}
	img.Kickstart.NetworkOnBoot = true

	instCust, err := customizations.GetInstaller()
	if err != nil {
		return nil, err
	}
	if instCust != nil && instCust.Modules != nil {
		img.InstallerCustomizations.EnabledAnacondaModules = append(img.InstallerCustomizations.EnabledAnacondaModules, instCust.Modules.Enable...)
		img.InstallerCustomizations.DisabledAnacondaModules = append(img.InstallerCustomizations.DisabledAnacondaModules, instCust.Modules.Disable...)
	}
	img.InstallerCustomizations.EnabledAnacondaModules = append(img.InstallerCustomizations.EnabledAnacondaModules,
		anaconda.ModuleUsers,
		anaconda.ModuleServices,
		anaconda.ModuleSecurity,
		// XXX: get from the imagedefs
		anaconda.ModuleNetwork,
		anaconda.ModulePayloads,
		anaconda.ModuleRuntime,
		anaconda.ModuleStorage,
	)

	img.Kickstart.OSTree = &kickstart.OSTree{
		OSName: "default",
	}
	img.InstallerCustomizations.LoraxTemplates = bootcdistro.LoraxTemplates(c.SourceInfo.OSRelease)
	img.InstallerCustomizations.LoraxTemplatePackage = bootcdistro.LoraxTemplatePackage(c.SourceInfo.OSRelease)

	// see https://github.com/osbuild/bootc-image-builder/issues/733
	img.ISOCustomizations.RootfsType = manifest.SquashfsRootfs

	installRootfsType, err := disk.NewFSType(c.RootFSType)
	if err != nil {
		return nil, err
	}
	img.InstallRootfsType = installRootfsType

	mf := manifest.New()

	foundDistro, foundRunner, err := bootcdistro.GetDistroAndRunner(c.SourceInfo.OSRelease)
	if err != nil {
		return nil, fmt.Errorf("failed to infer distro and runner: %w", err)
	}
	mf.Distro = foundDistro

	_, err = img.InstantiateManifest(&mf, repoConfigs, foundRunner, rng)
	return &mf, err
}
