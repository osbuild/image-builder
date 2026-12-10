package defs

import (
	"github.com/osbuild/image-builder/pkg/customizations/fsnode"
	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/osbuild/image-builder/pkg/disk"
	"github.com/osbuild/image-builder/pkg/manifest"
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

	// The filename of the exported artifact
	Filename string `yaml:"filename,omitempty"`

	// MIMEType for the exported artifact
	MIMEType string `yaml:"mime_type,omitempty"`

	// Whether the exported artifact is a bootable image
	Bootable bool `yaml:"bootable,omitempty"`

	// Compression type for the exported artifact
	Compression string `yaml:"compression,omitempty"`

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
	Enabled    bool `yaml:"enabled,omitempty"`
	NoZeroConf bool `yaml:"no_zero_conf,omitempty"`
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
