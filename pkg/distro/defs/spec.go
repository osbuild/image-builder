package defs

import (
	"fmt"
	"maps"
	"slices"

	"github.com/osbuild/image-builder/internal/common"
	"github.com/osbuild/image-builder/pkg/customizations/fsnode"
	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/osbuild/image-builder/pkg/disk"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/manifest"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/rpmmd"
)

// TODO: Filename, MIMEType, Bootable, and Compression can all be grouped
// together along with each value in Exports to describe each exported artifact
// separately.

// ImageSpec defines the full specification for a single image build.
type ImageSpec struct {

	// Names for the image. This is constructed from the old image type name
	// (qcow2, ami) and its aliases.
	Names []string `yaml:"names,omitempty"`

	// Artifact description and configuration. This defines the properties of
	// the exported artifact itself.
	Artifact ArtifactConfig `yaml:"artifact,omitempty"`

	// List of pipeline names that should be exported when building this image
	Exports []string `yaml:"exports,omitempty"`

	// DefaultSize of the image
	DefaultSize datasizes.Size `yaml:"default_size,omitempty"` // TODO: move to partition table

	// Blueprint configuration for this image type. This defines how the
	// Blueprint, the end-user configuration, interacts with the image
	// specification. It is primarily used to define which Blueprint
	// customizations are supported for this image type.
	Blueprint BlueprintConfig `yaml:"blueprint,omitempty"`

	// Content (packages, containers, files) for the image
	Content ContentConfig `yaml:"content,omitempty"`

	// Configuration options for the system itself (i.e. runtime configuration)
	System SystemConfig `yaml:"system,omitempty"`

	// ISO build configuration
	ISO ISOConfig `yaml:"iso,omitempty"`

	// Installer configuration options. This is primarily for configuring
	// Anaconda and its runtime environment, but may be expanded to include
	// other installers.
	Installer InstallerConfig `yaml:"installer,omitempty"`

	// Partitioning configuration options
	Partitioning PartitioningConfig `yaml:"partitioning,omitempty"`

	// The name of the Linux distribution, with version, for this image (e.g.
	// "fedora-40")
	DistributionName string `yaml:"distribution_name"`

	// The name of the package dependency resolver for this image /
	// distribution. Currently only "osbuild-depsolve-dnf" is supported.
	Depsolver string `yaml:"depsolver"`

	// The name of the package manager that will be used to install packages
	// for the image. Currently, only "rpm" is supported.
	PackageManager string `yaml:"package_manager"`

	// UEFI vendor name
	UEFIVendor string `yaml:"uefi_vendor"`

	// Machine architecture name for the image
	Architecture string `yaml:"architecture"`

	// The bootloader to be used for this image
	Bootloader string `yaml:"bootloader"`

	// FunctionName defines the name of the pipeline generation function for
	// this image. This is related to the kind of image (disk, installer, etc)
	// that this image spec defines.
	// TODO: link to a resource (internal or external) that names and describes
	// the image functions.
	FunctionName string `yaml:"function,omitempty"`
}

type ArtifactConfig struct {
	// The filename of the exported artifact
	Filename string `yaml:"filename,omitempty"`

	// MIMEType for the exported artifact
	MIMEType string `yaml:"mime_type,omitempty"`

	// Whether the exported artifact is a bootable image
	Bootable bool `yaml:"bootable,omitempty"`

	// Compression type for the exported artifact
	Compression string `yaml:"compression,omitempty"`
}

type BlueprintConfig struct {
	SupportedOptions []string `yaml:"supported_options,omitempty"`
	RequiredOptions  []string `yaml:"required_options,omitempty"`
}

type ContentConfig struct {
	RPMs   RPMsConfig         `yaml:"rpms,omitempty"`
	OSTree OSTreeCommitConfig `yaml:"ostree,omitempty"`
	Files  []fsnode.File      `yaml:"files,omitempty"`
}

type RPMsConfig struct {
	Options RPMsOptionsConfig           `yaml:"options,omitempty"`
	Sets    map[string]rpmmd.PackageSet `yaml:"sets,omitempty"`
}

type RPMsOptionsConfig struct {
	InstallWeakDeps bool     `yaml:"install_weak_deps,omitempty"`
	InstallLangs    []string `yaml:"install_langs,omitempty"`
	ExcludeDocs     bool     `yaml:"exclude_docs,omitempty"`
}

type OSTreeCommitConfig struct {
	Name       string `yaml:"name,omitempty"`
	RemoteName string `yaml:"remote_name,omitempty"`
	Ref        string `yaml:"ref,omitempty"`
	URL        string `yaml:"url,omitempty"`
}

type SystemConfig struct {
	KernelOptions       []string         `yaml:"kernel_options,omitempty"`
	Locale              string           `yaml:"locale,omitempty"`
	DefaultKernel       string           `yaml:"default_kernel,omitempty"`
	UpdateDefaultKernel bool             `yaml:"update_default_kernel,omitempty"`
	Hostname            string           `yaml:"hostname,omitempty"`
	Systemd             SystemdConfig    `yaml:"systemd,omitempty"`
	Init                InitConfig       `yaml:"init,omitempty"`
	Keyboard            KeyboardConfig   `yaml:"keyboard,omitempty"`
	Time                TimeConfig       `yaml:"time,omitempty"`
	Modprobe            ModprobeConfigs  `yaml:"modprobe,omitempty"`
	Network             NetworkConfig    `yaml:"network,omitempty"`
	CloudInit           CloudInitConfigs `yaml:"cloud_init,omitempty"`
	Sshd                SshdConfig       `yaml:"sshd,omitempty"`
	Security            SecurityConfig   `yaml:"security,omitempty"`
	RPM                 RPMConfig        `yaml:"rpm,omitempty"`
	Ignition            IgnitionConfig   `yaml:"ignition,omitempty"`
	RootUser            RootUserConfig   `yaml:"root_user,omitempty"`
	OSTree              OSTreeConfig     `yaml:"ostree,omitempty"`
	Bootupd             BootupdConfig    `yaml:"bootupd,omitempty"` // NOTE: move under bootloader?

	// NOTE: the following options, ostree_server and oci, need a lot of work
	// to be a bit more generic
	OSTreeServer OSTreeServerConfig `yaml:"ostree_server,omitempty"`
	OCI          OCIConfig          `yaml:"oci,omitempty"`
}

type PartitioningConfig struct {
	RequiredPartitionSizes map[string]datasizes.Size `yaml:"required_partition_sizes,omitempty"`
	PartitionTable         disk.PartitionTable       `yaml:"partition_table,omitempty"`
}

type SystemdConfig struct {
	DefaultTarget string          `yaml:"default_target,omitempty"`
	MachineID     MachineIDConfig `yaml:"machine_id,omitempty"`
	Services      SystemdServices `yaml:"services,omitempty"`
	Logind        SystemdLogind   `yaml:"logind,omitempty"`
	Dropins       SystemdDropins  `yaml:"dropins,omitempty"`
	Presets       SystemdPresets  `yaml:"presets,omitempty"`
}

type MachineIDConfig struct {
	FirstBoot string `yaml:"first_boot,omitempty"`
}

type SystemdServices struct {
	Enable  []string `yaml:"enable,omitempty"`
	Disable []string `yaml:"disable,omitempty"`
	Mask    []string `yaml:"mask,omitempty"`
}

type SystemdLogind struct {
	Configs SystemdLogindDropins `yaml:"configs,omitempty"`
}

type SystemdLogindDropins []SystemdLogindDropin

type SystemdLogindDropin struct {
	Filename string       `yaml:"filename,omitempty"`
	Config   LogindConfig `yaml:"config,omitempty"`
}

type LogindConfig struct {
	NAutoVTs  *int `yaml:"NAutoVTs,omitempty"`
	ReserveVT *int `yaml:"ReserveVT,omitempty"`
}

type InitConfig struct {
	Dracut Dracuts `yaml:"dracut,omitempty"`
}

type Dracuts []Dracut

type Dracut struct {
	Filename string       `yaml:"filename,omitempty"`
	Config   DracutConfig `yaml:"config,omitempty"`
}

type DracutConfig struct {
	AddDrivers []string `yaml:"add_drivers,omitempty"`
	AddModules []string `yaml:"add_modules,omitempty"`
}

type LoraxConfig struct {
	TemplatePackage string                            `yaml:"template_package,omitempty"`
	Templates       []manifest.InstallerLoraxTemplate `yaml:"templates,omitempty"`

	LogosPackage   string `yaml:"logos_package,omitempty"`
	ReleasePackage string `yaml:"release_package,omitempty"`
}

type KeyboardConfig struct {
	Keymap  string   `yaml:"keymap,omitempty"`
	Layouts []string `yaml:"layouts,omitempty"`
}

type TimeConfig struct {
	Timezone   string     `yaml:"timezone,omitempty"`
	NTPServers NTPServers `yaml:"ntp_servers,omitempty"`
	LeapsecTz  *string    `yaml:"leapsectz,omitempty"`
}

type NTPServers []NTPServer

type NTPServer struct {
	Hostname string `yaml:"hostname,omitempty"`
	Minpoll  *int   `yaml:"minpoll,omitempty"`
	Maxpoll  *int   `yaml:"maxpoll,omitempty"`
	Iburst   *bool  `yaml:"iburst,omitempty"`
	Prefer   *bool  `yaml:"prefer,omitempty"`
}

type ModprobeConfigs []ModprobeConfig

type ModprobeConfig struct {
	Filename string           `yaml:"filename,omitempty"`
	Commands ModprobeCommands `yaml:"commands,omitempty"`
}

type ModprobeCommands []ModprobeCommand

type ModprobeCommand struct {
	Command    string `yaml:"command,omitempty"`
	ModuleName string `yaml:"modulename,omitempty"`
	Cmdline    string `yaml:"cmdline,omitempty"`
}

type NetworkConfig struct {
	// Enable or disable networking via /etc/sysconfig/network
	Enabled bool `yaml:"enabled,omitempty"`
	// Disable the zero configuration network suite via /etc/sysconfig/network
	NoZeroConf bool `yaml:"no_zero_conf,omitempty"`
	// Firewall configuration options
	Firewall FirewallConfig `yaml:"firewall,omitempty"`
}

type FirewallConfig struct {
	Ports            []string       `yaml:"ports,omitempty"`
	EnabledServices  []string       `yaml:"enabled_services,omitempty"`
	DisabledServices []string       `yaml:"disabled_services,omitempty"`
	DefaultZone      string         `yaml:"default_zone,omitempty" yaml:"default_zone,omitempty"`
	Zones            []FirewallZone `yaml:"zones,omitempty"` // TODO: consider changing to map[string][]string
}

func (c FirewallConfig) Unset() bool {
	return len(c.Ports) == 0 && len(c.EnabledServices) == 0 && len(c.DisabledServices) == 0 && c.DefaultZone == "" && len(c.Zones) == 0
}

type FirewallZone struct {
	Name    string   `yaml:"name,omitempty"`
	Sources []string `yaml:"sources,omitempty"`
}

type CloudInitConfigs []CloudInit

type CloudInit struct {
	Filename string          `yaml:"filename,omitempty"`
	Config   CloudInitConfig `yaml:"config,omitempty"`
}

type CloudInitConfig struct {
	SystemInfo     *CloudInitConfigSystemInfo `yaml:"system_info,omitempty"`
	DatasourceList []string                   `yaml:"datasource_list,omitempty"`
}

type CloudInitConfigSystemInfo struct {
	DefaultUser *CloudInitConfigDefaultUser `yaml:"default_user,omitempty"`
}

type CloudInitConfigDefaultUser struct {
	Name string `yaml:"name,omitempty"`
}

type SshdConfig struct {
	PasswordAuthentication *bool `yaml:"password_authentication,omitempty"`
}

type RPMConfig struct {
	Macros []RPMMacroFileConfig `yaml:"macros,omitempty"`
}

type RPMMacroFileConfig struct {
	Filename string          `yaml:"filename"`
	Macros   RPMMacrosConfig `yaml:"macros,omitempty"`
}

type RPMMacrosConfig struct {
	InstallLangs []string `yaml:"install_langs,omitempty"`
}

type SecurityConfig struct {
	Compliance ComplianceConfig `yaml:"compliance,omitempty"`
	SELinux    SELinuxConfig    `yaml:"selinux,omitempty"`
}

type ComplianceConfig struct {
	DefaultDatastream string `yaml:"default_datastream,omitempty"`
}

type SELinuxConfig struct {
	Disabled bool `yaml:"disabled,omitempty"`
}

type SystemdDropins []SystemdDropin

type SystemdDropin struct {
	Unit   string              `yaml:"unit,omitempty"`
	Dropin string              `yaml:"dropin,omitempty"`
	Type   string              `yaml:"type,omitempty"`
	Config SystemdDropinConfig `yaml:"config,omitempty"`
}

type SystemdDropinConfig struct {
	Service SystemdDropinService `yaml:"service,omitempty"`
	Unit    SystemdDropinUnit    `yaml:"unit,omitempty"`
}

type SystemdDropinService struct {
	Environment     []KeyValue `yaml:"environment,omitempty"`
	EnvironmentFile []string   `yaml:"environment_file,omitempty"`
}

type SystemdDropinUnit struct {
	ConditionPathExists string `yaml:"condition_path_exists,omitempty"`
}

type SystemdPresets []SystemdPreset

type SystemdPreset struct {
	Name  string `yaml:"name,omitempty"`
	State string `yaml:"state,omitempty"`
}

type ISOConfig struct {
	Label        string                `yaml:"label,omitempty"`
	Preparer     string                `yaml:"preparer,omitempty"`
	Publisher    string                `yaml:"publisher,omitempty"`
	ExcludePaths []string              `yaml:"exclude_paths,omitempty"`
	Rootfs       ISORootfsConfig       `yaml:"rootfs,omitempty"`
	BootType     *manifest.ISOBootType `yaml:"boot_type,omitempty"`
	Grub2        Grub2Config           `yaml:"grub2,omitempty"`
}

type ISORootfsConfig struct {
	Type     *manifest.ISORootfsType `yaml:"type,omitempty"`
	Excludes []string                `yaml:"excludes,omitempty"`
}

type InstallerConfig struct {
	Anaconda AnacondaConfig `yaml:"anaconda,omitempty"`
	Dracut   DracutConfig   `yaml:"dracut,omitempty"`
	Lorax    LoraxConfig    `yaml:"lorax,omitempty"`

	RPMs RPMsConfig `yaml:"rpms,omitempty"`
}

type AnacondaConfig struct {
	Variant        string   `yaml:"variant,omitempty"`
	EnabledModules []string `yaml:"enabled_modules,omitempty"`
}

type Grub2Config struct {
	DefaultMenuEntry int `yaml:"default_menu_entry,omitempty"`
}

type IgnitionConfig struct {
	Platform string `yaml:"platform,omitempty"`
}

type RootUserConfig struct {
	Lock bool `yaml:"lock,omitempty"`
}

type OSTreeConfig struct {
	Sysroot OSTreeSysrootConfig `yaml:"sysroot,omitempty"`
}

type OSTreeSysrootConfig struct {
	ReadOnly bool `yaml:"readonly,omitempty"`
}

type BootupdConfig struct {
	GenerateMetadata bool `yaml:"generate_metadata,omitempty"`
}

type OSTreeServerConfig struct {
	Port       string `yaml:"port,omitempty"`
	ConfigPath string `yaml:"config_path,omitempty"`
}

type OCIConfig struct {
	Archive OCIArchiveConfig `yaml:"archive,omitempty"`
}

type OCIArchiveConfig struct {
	Command      []string `yaml:"cmd,omitempty"`
	ExposedPorts []string `yaml:"exposed_ports,omitempty"`
}

type KeyValue struct {
	Key   string `yaml:"key"`
	Value string `yaml:"value"`
}

// v is a tiny wrapper around common.ValueOrEmpty to make it easier to read in
// the large imageType -> ImageSpec mapping below.
func v[T any](p *T) T {
	return common.ValueOrEmpty(p)
}

// pclone copies the value of a pointer to a new pointer of the same type. If
// the pointer is nil, a new nil pointer of the same type is returned.
func pclone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	clone := new(T)
	*clone = *p
	return clone
}

// ImageSpecFrom converts an imageType to the equivalent ImageSpec. It
// deep-clones all slices, maps and pointer types, so the original imageType
// and the returned ImageSpec have no shared data.
func ImageSpecFrom(it *imageType) (ImageSpec, error) {
	if it == nil {
		return ImageSpec{}, fmt.Errorf("cannot convert nil imageType")
	}

	allPackageSets := clonePackageSets(it.packageSets)

	pt, err := clonePartitionTable(it.partitionTable)
	if err != nil {
		return ImageSpec{}, fmt.Errorf("partition table cloning failed: %w", err)
	}

	spec := ImageSpec{
		Names: append([]string{it.Name()}, it.Aliases()...),
		Artifact: ArtifactConfig{
			Filename:    it.Filename(),
			MIMEType:    it.MIMEType(),
			Bootable:    it.bootable,
			Compression: it.compression,
		},
		Exports:     slices.Clone(it.Exports()),
		DefaultSize: it.defaultSize,
		Blueprint: BlueprintConfig{
			SupportedOptions: slices.Clone(it.blueprint.SupportedOptions),
			RequiredOptions:  slices.Clone(it.blueprint.RequiredOptions),
		},
		Content: ContentConfig{
			RPMs: RPMsConfig{
				Options: RPMsOptionsConfig{
					InstallWeakDeps: v(it.installWeakDeps),
					InstallLangs:    slices.Clone(it.imageConfig.InstallLangs),
					ExcludeDocs:     v(it.imageConfig.ExcludeDocs),
				},
				// The names of package sets on ImageSpec are arbitrary and
				// carry no meaning. They are used to identify the purpose or
				// source of a set of packages when defining an image, but do
				// not affect the manifest generation
				Sets: map[string]rpmmd.PackageSet{"os": allPackageSets["os"]},
			},
			OSTree: OSTreeCommitConfig{
				Name:       it.ostree.Name,
				RemoteName: it.ostree.RemoteName,
				Ref:        it.OSTreeRef(),
				URL:        it.OSTreeURL(),
			},
			Files: cloneFiles(it.imageConfig.Files),
		},
		System: SystemConfig{
			KernelOptions:       slices.Clone(it.imageConfig.KernelOptions),
			Locale:              v(it.imageConfig.Locale),
			DefaultKernel:       v(it.imageConfig.DefaultKernel),
			UpdateDefaultKernel: v(it.imageConfig.UpdateDefaultKernel),
			Hostname:            v(it.imageConfig.Hostname),
			Systemd: SystemdConfig{
				DefaultTarget: v(it.imageConfig.DefaultTarget),
				MachineID: MachineIDConfig{
					FirstBoot: machineIDfirstBoot(it.imageConfig.MachineIdUninitialized),
				},
				Services: SystemdServices{
					Enable:  slices.Clone(it.imageConfig.EnabledServices),
					Disable: slices.Clone(it.imageConfig.DisabledServices),
					Mask:    slices.Clone(it.imageConfig.MaskedServices),
				},
				Logind: SystemdLogind{
					Configs: convertLogindDropins(it.imageConfig.SystemdLogind),
				},
				Dropins: convertSystemdDropins(it.imageConfig.SystemdDropin),
				Presets: convertSystemdPresets(it.imageConfig.Presets),
			},
			Init: InitConfig{
				Dracut: convertDracutConfigs(it.imageConfig.DracutConf),
			},
			Keyboard: KeyboardConfig{
				Keymap:  v(it.imageConfig.Keyboard).Keymap,
				Layouts: slices.Clone(v(v(it.imageConfig.Keyboard).X11Keymap).Layouts),
			},
			Time: TimeConfig{
				Timezone:   v(it.imageConfig.Timezone),
				NTPServers: convertNTPserverConfigs(it.imageConfig.TimeSynchronization),
				LeapsecTz:  pclone(v(it.imageConfig.TimeSynchronization).LeapsecTz),
			},
			Modprobe: convertModprobeConfigs(it.imageConfig.Modprobe),
			Network: NetworkConfig{
				Enabled:    v(it.imageConfig.Sysconfig).Networking,
				NoZeroConf: v(it.imageConfig.Sysconfig).NoZeroConf,
				Firewall: FirewallConfig{
					Ports:            slices.Clone(v(it.imageConfig.Firewall).Ports),
					EnabledServices:  slices.Clone(v(it.imageConfig.Firewall).EnabledServices),
					DisabledServices: slices.Clone(v(it.imageConfig.Firewall).DisabledServices),
					DefaultZone:      v(it.imageConfig.Firewall).DefaultZone,
					Zones:            cloneFirwallZones(v(it.imageConfig.Firewall).Zones),
				},
			},
			CloudInit: convertCloudInitConfigs(it.imageConfig.CloudInit),
			Sshd: SshdConfig{
				PasswordAuthentication: pclone(v(it.imageConfig.SshdConfig).Config.PasswordAuthentication),
			},
			Security: SecurityConfig{
				Compliance: ComplianceConfig{
					DefaultDatastream: v(it.imageConfig.DefaultOSCAPDatastream),
				},
				SELinux: SELinuxConfig{
					Disabled: v(it.imageConfig.NoSELinux),
				},
			},
			RPM: RPMConfig{
				Macros: convertRPMmacros(it.imageConfig.RPM),
			},
			Ignition: IgnitionConfig{
				Platform: v(it.imageConfig.IgnitionPlatform),
			},
			RootUser: RootUserConfig{
				Lock: v(it.imageConfig.LockRootUser),
			},
			OSTree: OSTreeConfig{
				Sysroot: OSTreeSysrootConfig{
					ReadOnly: v(it.imageConfig.OSTreeConfSysrootReadOnly),
				},
			},
			Bootupd: BootupdConfig{
				GenerateMetadata: v(it.imageConfig.BootupdGenMetadata),
			},
			OSTreeServer: OSTreeServerConfig{
				Port:       v(it.imageConfig.OSTreeServer).Port,
				ConfigPath: v(it.imageConfig.OSTreeServer).ConfigPath,
			},
			OCI: OCIConfig{
				Archive: OCIArchiveConfig{
					Command:      slices.Clone(v(v(it.imageConfig.OCI).Archive).Cmd),
					ExposedPorts: slices.Clone(v(v(it.imageConfig.OCI).Archive).ExposedPorts),
				},
			},
		},
		ISO: ISOConfig{
			Label:        it.isoLabel,
			Preparer:     v(it.isoConfig.Preparer),
			Publisher:    v(it.isoConfig.Publisher),
			ExcludePaths: slices.Clone(it.isoConfig.ExcludePaths),
			Rootfs: ISORootfsConfig{
				Type:     it.isoConfig.RootfsType,
				Excludes: slices.Clone(it.isoConfig.RootfsExcludes),
			},
			BootType: it.isoConfig.BootType,
			Grub2: Grub2Config{
				DefaultMenuEntry: v(it.installerConfig.DefaultMenu),
			},
		},
		Installer: InstallerConfig{
			Anaconda: AnacondaConfig{
				Variant:        it.variant,
				EnabledModules: slices.Clone(it.installerConfig.EnabledAnacondaModules),
			},
			Dracut: DracutConfig{
				AddDrivers: slices.Clone(it.installerConfig.AdditionalDrivers),
				AddModules: slices.Clone(it.installerConfig.AdditionalDracutModules),
			},
			Lorax: LoraxConfig{
				TemplatePackage: v(it.installerConfig.LoraxTemplatePackage),
				Templates:       slices.Clone(it.installerConfig.LoraxTemplates),
				LogosPackage:    v(it.installerConfig.LoraxLogosPackage),
				ReleasePackage:  v(it.installerConfig.LoraxReleasePackage),
			},
			RPMs: RPMsConfig{
				Options: RPMsOptionsConfig{
					InstallWeakDeps: v(it.installerConfig.InstallWeakDeps),
					InstallLangs:    nil,   // no imageType equivalent
					ExcludeDocs:     false, // no imageType equivalent
				},
				// The names of package sets on ImageSpec are arbitrary and
				// carry no meaning. They are used to identify the purpose or
				// source of a set of packages when defining an image, but do
				// not affect the manifest generation
				Sets: map[string]rpmmd.PackageSet{"installer": allPackageSets["installer"]},
			},
		},
		Partitioning: PartitioningConfig{
			RequiredPartitionSizes: maps.Clone(it.requiredPartitionSizes),
			PartitionTable:         pt,
		},
		DistributionName: it.arch.distro.Name(),
		Depsolver:        "osbuild-depsolve-dnf",
		PackageManager:   "rpm",
		UEFIVendor:       it.platform.GetUEFIVendor(),
		Architecture:     it.arch.Name(),
		Bootloader:       it.platform.GetBootloader().String(),
		FunctionName:     it.functionName,
	}
	return spec, nil
}

// Convert ImageConfig.MachineIdUninitialized to
// config.System.Systemd.MachineID.FirstBoot string.
func machineIDfirstBoot(idUninit *bool) string {
	if v(idUninit) {
		return "yes"
	}

	return ""
}

func clonePackageSets(sets map[string]rpmmd.PackageSet) map[string]rpmmd.PackageSet {
	if len(sets) == 0 {
		return nil
	}

	clone := make(map[string]rpmmd.PackageSet, len(sets))
	for name, ps := range sets {
		clone[name] = rpmmd.PackageSet{
			Include:         slices.Clone(ps.Include),
			Exclude:         slices.Clone(ps.Exclude),
			EnabledModules:  slices.Clone(ps.EnabledModules),
			Repositories:    cloneRepositories(ps.Repositories),
			InstallWeakDeps: ps.InstallWeakDeps,
		}
	}
	return clone
}

func cloneRepositories(repos []rpmmd.RepoConfig) []rpmmd.RepoConfig {
	if len(repos) == 0 {
		return nil
	}

	clone := make([]rpmmd.RepoConfig, len(repos))
	for idx, repo := range repos {
		clone[idx] = rpmmd.RepoConfig{
			Id:             repo.Id,
			Name:           repo.Name,
			BaseURLs:       slices.Clone(repo.BaseURLs),
			Metalink:       repo.Metalink,
			MirrorList:     repo.MirrorList,
			GPGKeys:        slices.Clone(repo.GPGKeys),
			CheckGPG:       pclone(repo.CheckGPG),
			CheckRepoGPG:   pclone(repo.CheckRepoGPG),
			Priority:       pclone(repo.Priority),
			IgnoreSSL:      pclone(repo.IgnoreSSL),
			MetadataExpire: repo.MetadataExpire,
			ModuleHotfixes: pclone(repo.ModuleHotfixes),
			RHSM:           repo.RHSM,
			Enabled:        pclone(repo.Enabled),
			ImageTypeTags:  slices.Clone(repo.ImageTypeTags),
			PackageSets:    slices.Clone(repo.PackageSets),
			SSLCACert:      repo.SSLCACert,
			SSLClientKey:   repo.SSLClientKey,
			SSLClientCert:  repo.SSLClientCert,
			Username:       repo.Username,
			Password:       repo.Password,
		}
	}
	return clone
}

// cloneFiles clones each element of files and returns a new slice. Note that
// the input is a slice of pointers but the function returns a slice of
// [fsnode.File].
func cloneFiles(files []*fsnode.File) []fsnode.File {
	if len(files) == 0 {
		return nil
	}
	clone := make([]fsnode.File, len(files))
	for idx, file := range files {
		clone[idx] = file.Clone()
	}
	return clone
}

func convertLogindDropins(logindStageOptions []*osbuild.SystemdLogindStageOptions) SystemdLogindDropins {
	if len(logindStageOptions) == 0 {
		return nil
	}

	dropins := make([]SystemdLogindDropin, len(logindStageOptions))
	for idx, options := range logindStageOptions {
		dropins[idx] = SystemdLogindDropin{
			Filename: options.Filename,
			Config: LogindConfig{
				NAutoVTs:  pclone(options.Config.Login.NAutoVTs),
				ReserveVT: pclone(options.Config.Login.ReserveVT),
			},
		}
	}
	return dropins
}

func convertSystemdDropins(dropinsOptions []*osbuild.SystemdUnitStageOptions) SystemdDropins {
	if len(dropinsOptions) == 0 {
		return nil
	}

	dropins := make([]SystemdDropin, len(dropinsOptions))
	for idx, options := range dropinsOptions {

		var service SystemdDropinService
		if options.Config.Service != nil {
			envOptions := options.Config.Service.Environment
			envVars := make([]KeyValue, len(envOptions))
			for idx, env := range envOptions {
				envVars[idx] = KeyValue{
					Key:   env.Key,
					Value: env.Value,
				}
			}

			envFile := slices.Clone(options.Config.Service.EnvironmentFile)
			service = SystemdDropinService{
				Environment:     envVars,
				EnvironmentFile: envFile,
			}
		}

		dropins[idx] = SystemdDropin{
			Unit:   options.Unit,
			Dropin: options.Dropin,
			Type:   string(options.UnitType),
			Config: SystemdDropinConfig{
				Service: service,
				Unit: SystemdDropinUnit{
					ConditionPathExists: v(options.Config.Unit).FileExists,
				},
			},
		}
	}
	return dropins
}

func convertSystemdPresets(presetsOptions []osbuild.Preset) SystemdPresets {
	if len(presetsOptions) == 0 {
		return nil
	}

	presets := make([]SystemdPreset, len(presetsOptions))
	for idx, options := range presetsOptions {
		presets[idx] = SystemdPreset{
			Name:  options.Name,
			State: string(options.State),
		}
	}

	return presets
}

func convertDracutConfigs(dracutOptions []*osbuild.DracutConfStageOptions) Dracuts {
	if len(dracutOptions) == 0 {
		return nil
	}

	dracuts := make([]Dracut, len(dracutOptions))
	for idx, options := range dracutOptions {
		dracuts[idx] = Dracut{
			Filename: options.Filename,
			Config: DracutConfig{
				AddDrivers: slices.Clone(options.Config.AddDrivers),
				AddModules: slices.Clone(options.Config.AddModules),
			},
		}
	}
	return dracuts
}

func convertModprobeConfigs(modprobeOptions []*osbuild.ModprobeStageOptions) ModprobeConfigs {
	if len(modprobeOptions) == 0 {
		return nil
	}

	modprobes := make([]ModprobeConfig, len(modprobeOptions))
	for idx, options := range modprobeOptions {
		modprobes[idx] = ModprobeConfig{
			Filename: options.Filename,
			Commands: convertModprobeCommands(options.Commands),
		}
	}
	return modprobes
}

func convertModprobeCommands(cmdlistOptions osbuild.ModprobeConfigCmdList) ModprobeCommands {
	if len(cmdlistOptions) == 0 {
		return nil
	}

	commands := make([]ModprobeCommand, len(cmdlistOptions))
	for idx, options := range cmdlistOptions {
		switch opt := options.(type) {
		case osbuild.ModprobeConfigCmdBlacklist:
			commands[idx] = ModprobeCommand{
				Command:    opt.Command,
				ModuleName: opt.Modulename,
			}
		case osbuild.ModprobeConfigCmdInstall:
			commands[idx] = ModprobeCommand{
				Command:    opt.Command,
				ModuleName: opt.Modulename,
				Cmdline:    opt.Cmdline,
			}
		default:
			panic(fmt.Sprintf("unhandled modprobe command type: %T", opt))
		}
	}
	return commands
}

func convertNTPserverConfigs(tsOptions *osbuild.ChronyStageOptions) NTPServers {
	if tsOptions == nil {
		return nil
	}

	servers := make([]NTPServer, len(tsOptions.Servers))
	for idx, options := range tsOptions.Servers {
		servers[idx] = NTPServer{
			Hostname: options.Hostname,
			Minpoll:  pclone(options.Minpoll),
			Maxpoll:  pclone(options.Maxpoll),
			Iburst:   pclone(options.Iburst),
			Prefer:   pclone(options.Prefer),
		}
	}

	return servers
}

func convertCloudInitConfigs(ciOptions []*osbuild.CloudInitStageOptions) CloudInitConfigs {
	if len(ciOptions) == 0 {
		return nil
	}

	configs := make([]CloudInit, len(ciOptions))
	for idx, options := range ciOptions {
		configs[idx] = CloudInit{
			Filename: options.Filename,
			Config: CloudInitConfig{
				DatasourceList: slices.Clone(options.Config.DatasourceList),
			},
		}

		if options.Config.SystemInfo != nil && options.Config.SystemInfo.DefaultUser != nil {
			configs[idx].Config.SystemInfo = &CloudInitConfigSystemInfo{
				DefaultUser: &CloudInitConfigDefaultUser{
					Name: options.Config.SystemInfo.DefaultUser.Name,
				},
			}
		}
	}
	return configs
}

func convertRPMmacros(macrosOptions *distro.RPMConfig) []RPMMacroFileConfig {
	if macrosOptions == nil || len(macrosOptions.Macros) == 0 {
		return nil
	}

	configs := make([]RPMMacroFileConfig, len(macrosOptions.Macros))
	for idx, options := range macrosOptions.Macros {
		configs[idx] = RPMMacroFileConfig{
			Filename: options.Filename,
			Macros: RPMMacrosConfig{
				InstallLangs: slices.Clone(options.Macros.InstallLangs),
			},
		}
	}

	return configs
}

func clonePartitionTable(orig *disk.PartitionTable) (disk.PartitionTable, error) {
	// The disk.PartitionTable type implements its own Clone() function. We
	// wrap it here for error handling.
	if orig == nil {
		return disk.PartitionTable{}, nil
	}

	clone, ok := orig.Clone().(*disk.PartitionTable)
	if !ok {
		return disk.PartitionTable{}, fmt.Errorf("disk.PartitionTable.Clone() did not return a PartitionTable type")
	}
	if clone == nil {
		return disk.PartitionTable{}, fmt.Errorf("disk.PartitionTable.Clone() returned nil")
	}
	return *clone, nil
}

func cloneFirwallZones(orig []osbuild.FirewallZone) []FirewallZone {
	if len(orig) == 0 {
		return nil
	}

	configs := make([]FirewallZone, len(orig))
	for idx, options := range orig {
		configs[idx] = FirewallZone{
			Name:    options.Name,
			Sources: slices.Clone(options.Sources),
		}
	}
	return configs
}
