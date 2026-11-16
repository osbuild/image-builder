package manifest

import (
	"errors"
	"fmt"
	"slices"

	"github.com/osbuild/image-builder/pkg/customizations/fsnode"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/rpmmd"
)

// UKIStrategy selects how a UKI is generated in the UKI pipeline. We start
// off with only using `kernel-install` as triggered by RPM scriptlets.
type UKIStrategy string

const UKIStrategyKernelInstall UKIStrategy = "kernel-install"

const (
	ukiBootRoot  = "/boot"
	ukiOutputDir = ukiBootRoot + "/EFI/Linux"

	// This configuration is used when we're building the UKI through the
	// kernel-install strategy; we need to configure kernel-install to actually
	// create a uki. We might want to make `uki_generator` configurable somewhere
	// in the future.
	kernelInstallConfigDir = "/etc/kernel/install.conf.d"
	kernelInstallConfig    = "layout=uki\ninitrd_generator=dracut\nuki_generator=ukify\n"

	// When using `kernel-install` and `60-ukify.install` the machine id gets inspected; if
	// the machine ID matches the configured entry-token (which is ... the machine-id on
	// Fedora) then the `60-ukify.install` plugin embeds the entry token into the kernel
	// arguments. The intent behind that is to preserve a machines identity in early
	// userspace. However, in our case we're not actually on a machine, we're *building*
	// a machine so we don't want ukify to embed the machine-id. So we set a temporary
	// entry token and machine-id that do *not* agree with eachother.

	// The entry token still affects the eventual filename of the UKI but that's the same
	// behavior as we currently have for our kernel-install behavior in the OS pipeline.
	ukiEntryToken = "ffffffffffffffffffffffffffffffff\n"
	ukiMachineID  = "11111111111111111111111111111111"
)

// Accept both the default strategy ("") which is to use kernel-install, and kernel-install
// explicitly.
func (s UKIStrategy) Validate() error {
	switch s {
	case "", UKIStrategyKernelInstall:
		return nil
	default:
		return fmt.Errorf("unsupported UKI strategy %q", s)
	}
}

// UKI builds a filesystem tree for producing a unified kernel image in various ways depending
// on the strategy in use. Other pipelines copy things out of this pipeline like the UKI itself
// or the matching kernel modules and/or firmware.
type UKI struct {
	Base
	PackageSet     rpmmd.PackageSet
	BaseRPMOptions osbuild.RPMStageOptions
	KernelName     string
	KernelVersion  string
	KernelCmdline  *osbuild.KernelCmdlineStageOptions
	Strategy       UKIStrategy

	repos     []rpmmd.RepoConfig
	depsolved *depsolvednf.DepsolveResult
	kernelVer string
}

func NewUKI(build Build, repos []rpmmd.RepoConfig) *UKI {
	p := &UKI{Base: NewBase("uki", build), repos: filterRepos(repos, "uki")}
	build.addDependent(p)
	return p
}

func (p *UKI) getBuildPackages(Distro) ([]string, error) {
	return []string{"rpm"}, nil
}

func (p *UKI) getPackageSetChain(Distro) ([]rpmmd.PackageSet, error) {
	if err := p.Strategy.Validate(); err != nil {
		return nil, err
	}
	if p.KernelName == "" {
		return nil, errors.New("UKI requires a kernel package")
	}
	set := p.PackageSet
	kernel := p.KernelName
	if p.KernelVersion != "" {
		kernel += "-" + p.KernelVersion
	}
	set.Include = append(slices.Clone(set.Include), kernel)
	set.Repositories = slices.Concat(set.Repositories, p.repos)
	return []rpmmd.PackageSet{set}, nil
}

func (p *UKI) serializeStart(inputs Inputs) error {
	if p.depsolved != nil {
		return errors.New("UKI: double call to serializeStart()")
	}
	if err := p.Strategy.Validate(); err != nil {
		return err
	}
	if p.KernelName == "" {
		return errors.New("UKI requires a kernel package")
	}
	pkg, err := inputs.Depsolved.Transactions.FindPackage(p.KernelName)
	if err != nil {
		return fmt.Errorf("UKI: %w", err)
	}
	p.depsolved = &inputs.Depsolved
	p.kernelVer = pkg.EVRA()
	return nil
}

func (p *UKI) serializeEnd() { p.depsolved = nil; p.kernelVer = "" }

func (p *UKI) getPackageSpecs() rpmmd.PackageList {
	if p.depsolved == nil {
		return nil
	}
	return p.depsolved.Transactions.AllPackages()
}

func (p *UKI) getInline() []string {
	return []string{kernelInstallConfig, ukiEntryToken}
}

func (p *UKI) serialize() (osbuild.Pipeline, error) {
	if p.depsolved == nil {
		return osbuild.Pipeline{}, fmt.Errorf("UKI: serialization not started")
	}
	pipeline, err := p.Base.serialize()
	if err != nil {
		return pipeline, err
	}
	var stages []*osbuild.Stage
	switch p.Strategy {
	case "", UKIStrategyKernelInstall:
		// RPM scriptlets invoke kernel-install in the UKI build tree so we need to set up
		// the relevant kernel-install configuration before we start our RPM stages.
		pipeline.AddStage(osbuild.NewMkdirStage(&osbuild.MkdirStageOptions{Paths: []osbuild.MkdirStagePath{
			{Path: ukiBootRoot, Parents: true, ExistOk: true},
			{Path: kernelInstallConfigDir, Parents: true, ExistOk: true},
		}}))
		config, err := fsnode.NewFile(kernelInstallConfigDir+"/image-builder.conf", nil, nil, nil, []byte(kernelInstallConfig))
		if err != nil {
			return pipeline, err
		}
		entryToken, err := fsnode.NewFile("/etc/kernel/entry-token", nil, nil, nil, []byte(ukiEntryToken))
		if err != nil {
			return pipeline, err
		}
		pipeline.AddStages(osbuild.GenFileNodesStages([]*fsnode.File{config, entryToken})...)
		if p.KernelCmdline != nil {
			pipeline.AddStage(osbuild.NewKernelCmdlineStage(p.KernelCmdline))
		}

		rpmOptions := p.BaseRPMOptions.Clone()
		rpmOptions.KernelInstallEnv = &osbuild.KernelInstallEnv{
			BootRoot:  ukiBootRoot,
			MachineID: ukiMachineID,
		}

		rpmStages, err := osbuild.GenRPMStagesFromTransactions(p.depsolved.Transactions, rpmOptions)
		if err != nil {
			return pipeline, err
		}
		stages = rpmStages
	default:
		return pipeline, fmt.Errorf("unsupported UKI strategy %q", p.Strategy)
	}
	if err != nil {
		return pipeline, err
	}
	pipeline.AddStages(stages...)
	return pipeline, nil
}
