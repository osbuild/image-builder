package manifest

import (
	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/customizations/fsnode"
	"github.com/osbuild/image-builder/pkg/depsolvednf"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/platform"
	"github.com/osbuild/image-builder/pkg/rpmmd"
	"github.com/osbuild/image-builder/pkg/runner"
)

var (
	DistroNames  = distroNames
	DISTRO_COUNT = _distro_count
)

func (p *OS) AddStagesForAllFilesAndInlineData(pipeline *osbuild.Pipeline, files []*fsnode.File) {
	p.addStagesForAllFilesAndInlineData(pipeline, files)
}

// NewTestOS is used in both internal and external package tests.
// TODO: make all tests external and define this only in the manifest_test
// package.
func NewTestOS() *OS {
	return NewTestOSWithPlatform(&platform.Data{
		Arch:         arch.ARCH_X86_64,
		BIOSPlatform: "i386-pc",
	})
}

func NewTestOSWithPlatform(pf *platform.Data) *OS {
	repos := []rpmmd.RepoConfig{}
	m := New()
	runner := &runner.Fedora{Version: 38}
	build := NewBuild(&m, runner, repos, nil)
	build.Checkpoint()

	os := NewOS(build, pf, repos)

	return os
}

func (p *OSTreeDeployment) AddStagesForAllFilesAndInlineData(pipeline *osbuild.Pipeline, files []*fsnode.File) {
	p.addStagesForAllFilesAndInlineData(pipeline, files, "ostree/ref")
}

func (p *Vagrant) GetMacAddress() string {
	return p.macAddress
}

func Serialize(p Pipeline) (osbuild.Pipeline, error) {
	return p.Serialize()
}

func SerializeWith(p Pipeline, inputs Inputs) (osbuild.Pipeline, error) {
	err := p.SerializeStart(inputs)
	if err != nil {
		return osbuild.Pipeline{}, err
	}
	return p.Serialize()
}

var MakeKickstartSudoersPost = makeKickstartSudoersPost

func GetInline(p Pipeline) []string {
	return p.GetInline()
}

func (p *OS) SerializeWithMockedTransactions() (osbuild.Pipeline, error) {
	repo := rpmmd.RepoConfig{Id: "dummy-repo-id"}
	transaction := depsolvednf.TransactionList{
		{
			{
				Name:     "pkg1",
				Checksum: rpmmd.Checksum{Type: "sha256", Value: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"},
				RepoID:   repo.Id,
				Repo:     &repo,
			},
		},
		{
			{
				Name:     "pkg2",
				Checksum: rpmmd.Checksum{Type: "sha256", Value: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"},
				RepoID:   repo.Id,
				Repo:     &repo,
			},
		},
	}
	err := p.SerializeStart(Inputs{
		Depsolved: depsolvednf.DepsolveResult{
			Transactions: transaction,
			Repos:        []rpmmd.RepoConfig{repo},
		},
	})
	if err != nil {
		return osbuild.Pipeline{}, err
	}
	return p.Serialize()
}
