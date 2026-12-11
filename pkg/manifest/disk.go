package manifest

import (
	"github.com/osbuild/image-builder/pkg/osbuild"
)

const UKIInstallType2 = "type2"

type DiskCustomizations struct {
	// What type of mount configuration should we create, systemd units, fstab
	// or none
	MountConfiguration osbuild.MountConfiguration

	// Which partitioning tooling is used to create the disk image(s)
	PartitioningTool osbuild.PartTool

	// If we have a separate UKI we might want to install it, this defines how
	// we do that (type1, type2, something else).
	UKIInstall string

	OVFVMWare osbuild.OVFVMWareStageOptions
}

func NewDiskCustomizations() DiskCustomizations {
	return DiskCustomizations{
		PartitioningTool: osbuild.PTSfdisk,
	}
}
