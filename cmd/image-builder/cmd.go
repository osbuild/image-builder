package main

import (
	"fmt"
	"log"
	"os"

	"github.com/osbuild/image-builder/internal/olog"
	"github.com/osbuild/image-builder/pkg/datasizes"
	ilog "github.com/osbuild/image-builder/pkg/olog"
	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
	"github.com/spf13/pflag"
)

func setupRootCmd() (*cobra.Command, error) {
	rootCmd := &cobra.Command{
		Use:   "image-builder",
		Short: "Build operating system images from a given distro/image-type/blueprint",
		Long: `Build operating system images from a given distribution,
image-type and blueprint.

Image-builder builds operating system images for a range of predefined
operating systems like Fedora, CentOS and RHEL with easy customizations support.`,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
		Run: func(cmd *cobra.Command, args []string) {
			// This is not the ideal way to implement this, but cobra does not
			// support lazy version strings and we need to call "osbuild" subprocess
			// to get its version.
			if versionFlag, err := cmd.Flags().GetBool("version"); err == nil && versionFlag {
				fmt.Fprintln(cmd.ErrOrStderr(), `Flag --version has been deprecated, use "image-builder version" instead`)
				fmt.Fprint(cmd.OutOrStdout(), prettyVersion())
			} else {
				_ = cmd.Help()
			}
		},
	}

	rootCmd.Flags().Bool("version", false, "Print version information and exit (deprecated: use \"image-builder version\" instead)")
	if err := rootCmd.Flags().MarkHidden("version"); err != nil {
		return nil, err
	}
	var forceRepoDir string
	rootCmd.PersistentFlags().StringVar(&forceRepoDir, "force-repo-dir", "", "Override the default repository search path for custom repository files")
	rootCmd.PersistentFlags().StringVar(&forceRepoDir, "force-data-dir", "", `Override the default data directory for e.g. custom repositories/*.json data`)
	if err := rootCmd.PersistentFlags().MarkDeprecated("force-data-dir", `Use --force-repo-dir instead`); err != nil {
		return nil, err
	}
	rootCmd.PersistentFlags().StringVar(&forceRepoDir, "data-dir", "", `Override the default data directory for e.g. custom repositories/*.json data`)
	if err := rootCmd.PersistentFlags().MarkDeprecated("data-dir", `Use --force-repo-dir instead`); err != nil {
		return nil, err
	}
	rootCmd.PersistentFlags().String("force-defs-dir", "", "Override the path to load YAML distro definitions from")
	if err := rootCmd.PersistentFlags().MarkHidden("force-defs-dir"); err != nil {
		return nil, err
	}
	rootCmd.PersistentFlags().StringArray("extra-repo", nil, `Add an extra repository during build (will *not* be gpg checked and not be part of the final image)`)
	rootCmd.PersistentFlags().StringArray("force-repo", nil, `Override the base repositories during build (these will not be part of the final image)`)
	rootCmd.PersistentFlags().String("output-dir", "", `Put output into the specified directory`)
	rootCmd.PersistentFlags().BoolP("verbose", "v", false, `Switch to verbose mode (more logging on stderr and verbose progress)`)
	registerMemProfileFlags(rootCmd)
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		memProfilePersistentPreRun(cmd, args)

		verbose, err := cmd.Flags().GetBool("verbose")
		if err != nil {
			return err
		}
		if verbose {
			olog.SetDefault(log.New(os.Stderr, "", 0))
			ilog.SetDefault(log.New(os.Stderr, "", 0))
		}
		return nil
	}

	rootCmd.SetOut(osStdout)
	rootCmd.SetErr(osStderr)

	bootcCmd, err := setupBootcCmd()
	if err != nil {
		return nil, err
	}
	rootCmd.AddCommand(bootcCmd)

	listCmd := setupListCmd()
	rootCmd.AddCommand(listCmd)

	versionCmd := setupVersionCmd()
	rootCmd.AddCommand(versionCmd)

	systemCmd := setupSystemCmd()
	rootCmd.AddCommand(systemCmd)

	manifestCmd, err := setupManifestCmd()
	if err != nil {
		return nil, err
	}
	rootCmd.AddCommand(manifestCmd)

	uploadCmd := setupUploadCmd()
	rootCmd.AddCommand(uploadCmd)

	buildCmd, err := setupBuildCmd()
	if err != nil {
		return nil, err
	}

	rootCmd.AddCommand(buildCmd)

	// add after the rest of the uploadCmd flag set is added to avoid
	// that build gets a "--to" parameter
	uploadCmd.Flags().String("to", "", "upload to the given cloud")

	describeCmd := setupDescribeCmd()
	rootCmd.AddCommand(describeCmd)

	pkgSearchCmd := setupPkgSearchCmd()
	rootCmd.AddCommand(pkgSearchCmd)

	docCmd := setupDocCmd(rootCmd)
	rootCmd.AddCommand(docCmd)

	taskCmd, err := setupTaskCmd()
	if err != nil {
		return nil, err
	}
	rootCmd.AddCommand(taskCmd)

	return rootCmd, nil
}

func setupBootcCmd() (*cobra.Command, error) {
	bootcCmd := &cobra.Command{
		Use:   "bootc",
		Short: "bootc-related commands",
		Args:  cobra.NoArgs,
	}

	bootcInspectCommand := &cobra.Command{
		Use:   "inspect",
		Short: "Show data gathered by `image-builder` for a container",
		RunE:  cmdBootcInspect,
		Args:  cobra.NoArgs,
	}
	bootcInspectCommand.Flags().String("ref", "", `bootc container ref`)
	if err := bootcInspectCommand.MarkFlagRequired("ref"); err != nil {
		return nil, err
	}
	bootcInspectCommand.Flags().String("variant", "", `deployment variant to inspect`)
	bootcInspectCommand.Flags().String("format", "", "Output in a specific format (yaml, json)")
	bootcCmd.AddCommand(bootcInspectCommand)

	bootcVariantsCommand := &cobra.Command{
		Use:   "variants",
		Short: "List available deployment variants for a container",
		RunE:  cmdBootcVariants,
		Args:  cobra.NoArgs,
	}
	bootcVariantsCommand.Flags().String("ref", "", `bootc container ref`)
	if err := bootcVariantsCommand.MarkFlagRequired("ref"); err != nil {
		return nil, err
	}
	bootcVariantsCommand.Flags().String("format", "", "Output in a specific format (text, json, yaml)")
	bootcCmd.AddCommand(bootcVariantsCommand)

	return bootcCmd, nil
}

func setupListCmd() *cobra.Command {
	listCmd := &cobra.Command{
		Use:          "list",
		Short:        "List buildable images, use --filter to limit further",
		RunE:         cmdListImages,
		SilenceUsage: true,
		Args:         cobra.NoArgs,
		Aliases:      []string{"list-images"},
	}
	listCmd.Flags().StringArray("filter", nil, `Filter distributions by a specific criteria (e.g. "type:iot*")`)
	listCmd.Flags().String("format", "", "Output in a specific format (text, json)")

	return listCmd
}

func setupVersionCmd() *cobra.Command {
	versionCmd := &cobra.Command{
		Use:   "version",
		Short: "Print version information",
		RunE:  cmdVersion,
		Args:  cobra.NoArgs,
	}
	versionCmd.Flags().String("format", "", "Output in a specific format (yaml, json)")

	return versionCmd
}

func setupSystemCmd() *cobra.Command {
	systemCmd := &cobra.Command{
		Use:   "system",
		Short: "Show system status information",
		RunE:  cmdSystem,
		Args:  cobra.NoArgs,
	}
	systemCmd.Flags().String("format", "", "Output in a specific format (yaml, json)")

	return systemCmd
}

func rpmmdFlag(cmd *cobra.Command) {
	cmd.Flags().String("rpmmd-cache", "", `osbuild directory to cache rpm metadata`)
}

func manifestFlags(cmd *cobra.Command) error {
	flagSet := pflag.NewFlagSet("manifest", pflag.ContinueOnError)
	flagSet.String("blueprint", "", `filename of a blueprint to customize an image`)
	flagSet.Int64("seed", 0, `rng seed, some values are derived randomly, pinning the seed allows more reproducibility if you need it. must be an integer. only used when changed.`)
	flagSet.String("arch", "", `build manifest for a different architecture`)
	flagSet.String("distro", "", `build manifest for a different distroname (e.g. centos-9)`)
	flagSet.String("ostree-ref", "", `OSTREE reference`)
	flagSet.String("ostree-parent", "", `OSTREE parent`)
	flagSet.String("ostree-url", "", `OSTREE url`)
	flagSet.String("bootc-ref", "", `bootc container ref`)
	flagSet.String("bootc-target-ref", "", `container ref to record for bootc updates (defaults to --bootc-ref)`)
	flagSet.String("bootc-variant", "", `deployment variant to use for the bootc container`)
	flagSet.String("bootc-build-ref", "", `bootc build container ref`)
	flagSet.String("bootc-installer-payload-ref", "", `bootc installer payload ref`)
	flagSet.String("bootc-default-fs", "", `default filesystem to use for the bootc install (e.g. ext4)`)
	flagSet.Bool("bootc-no-default-kernel-args", false, `don't use the default kernel arguments`)
	flagSet.Bool("bootc-pull-container", false, `pull bootc container from remote location instead of using it from local container storage`)

	var imageSize datasizes.Size
	flagSet.TextVar(&imageSize, "image-size", imageSize, `override the default image size (e.g. 1 GiB)`)
	flagSet.Bool("use-librepo", true, `use librepo to download packages (disable if you use old versions of osbuild)`)
	if err := flagSet.MarkHidden("use-librepo"); err != nil {
		return err
	}
	flagSet.Bool("with-sbom", false, `export SPDX SBOM document`)
	flagSet.Bool("with-rpmlist", false, `export RPM list as JSON`)
	if err := flagSet.MarkHidden("with-rpmlist"); err != nil {
		return err
	}
	flagSet.Bool("ignore-warnings", false, `ignore warnings during manifest generation`)
	flagSet.String("registrations", "", `filename of a registrations file with e.g. subscription details`)
	flagSet.Bool("preview", true, `override distro default preview state if passed`)
	if err := flagSet.MarkHidden("preview"); err != nil {
		return err
	}

	cmd.Flags().AddFlagSet(flagSet)

	rpmmdFlag(cmd)

	return nil
}

func setupManifestCmd() (*cobra.Command, error) {
	manifestCmd := &cobra.Command{
		Use:          "manifest <image-type>",
		Short:        "Build manifest for the given image-type, e.g. qcow2 (tip: combine with --distro, --arch)",
		Long:         "Build a manifest for the selected image type. The --image-size flag accepts bytes or a value with a data-size unit.",
		Example:      "  image-builder manifest qcow2 --image-size \"1 GiB\"",
		RunE:         cmdManifest,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		Hidden:       true,
	}
	if err := manifestFlags(manifestCmd); err != nil {
		return nil, err
	}
	return manifestCmd, nil
}

func uploadFlags(cmd *cobra.Command) {
	flagSet := pflag.NewFlagSet("upload", pflag.ContinueOnError)
	flagSet.String("aws-ami-name", "", "name for the AMI in AWS (only for --to=aws)")
	flagSet.String("aws-bucket", "", "target S3 bucket name for intermediate storage when creating AMI (only for --to=aws)")
	flagSet.String("aws-region", "", "target region for AWS uploads (only for --to=aws)")
	flagSet.String("aws-profile", "", "name of the AWS credentials profile (only for --to=aws)")
	flagSet.StringArray("aws-tag", []string{}, "tag the AMI with this Key=Value (only for --to=aws)")
	flagSet.String("aws-boot-mode", "", "boot mode for the AMI: legacy-bios, uefi, uefi-preferred (only for --to=aws)")
	flagSet.String("libvirt-connection", "", "connection URI (only for --to=libvirt)")
	flagSet.String("libvirt-pool", "", "pool name (only for --to=libvirt)")
	flagSet.String("libvirt-volume", "", "volume name (only for --to=libvirt)")
	flagSet.String("openstack-image", "", "name for the uploaded image (only for --to=openstack)")
	flagSet.String("openstack-disk-format", "raw", "the disk format of a virtual machine image (only for --to=openstack)")
	flagSet.String("openstack-container-format", "bare", "this indicates if the image contains metadata about the VM (only for --to=openstack)")
	flagSet.String("ibmcloud-bucket", "", "target bucket name for storing the image (only for --to=ibmcloud)")
	flagSet.String("ibmcloud-region", "", "target region for IBM Cloud uploads (only for --to=ibmcloud)")
	flagSet.String("ibmcloud-image-name", "", "name for the uploaded image (only for --to=ibmcloud)")
	flagSet.String("azure-client-id", "", "Azure client ID (only for --to=azure)")
	flagSet.String("azure-client-secret", "", "Azure client secret (only for --to=azure)")
	flagSet.String("azure-tenant", "", "Azure tenant ID (only for --to=azure)")
	flagSet.String("azure-subscription", "", "Azure subscription ID (only for --to=azure)")
	flagSet.String("azure-resource-group", "", "Azure resource group (only for --to=azure)")
	flagSet.String("azure-image-name", "", "name for the uploaded image (only for --to=azure)")
	flagSet.String("oci-bucket", "", "target Object Storage bucket name (only for --to=oci)")
	flagSet.String("oci-namespace", "", "target Object Storage namespace (only for --to=oci)")
	flagSet.String("oci-compartment-id", "", "target compartment OCID (only for --to=oci)")
	flagSet.String("oci-image-name", "", "name for the custom image (only for --to=oci)")
	flagSet.String("arch", "", "upload for the given architecture")
	flagSet.String("format", "", "output in a specific format (yaml, json)")

	cmd.Flags().AddFlagSet(flagSet)
}

const uploadAuthHelp = `For AWS uploads, credentials are read from the standard AWS credentials chain,
including environment variables, shared configuration and credentials files, and
instance profiles. Use --aws-profile to select a named profile.

For Azure uploads, omit both --azure-client-id and --azure-client-secret to use
Azure CLI credentials after authenticating with az login. For service principal
authentication, provide --azure-client-id, --azure-client-secret, and --azure-tenant.
The tenant is optional with Azure CLI credentials.

For OCI uploads, credentials are read from the standard OCI configuration.`

func setupUploadCmd() *cobra.Command {
	uploadCmd := &cobra.Command{
		Use:          "upload <image-path>",
		Short:        "Upload the given image from <image-path>",
		Long:         "Upload the given image from <image-path>.\n\n" + uploadAuthHelp,
		RunE:         cmdUpload,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
	}

	uploadFlags(uploadCmd)

	return uploadCmd
}

func cacheFlag(cmd *cobra.Command) {
	cmd.Flags().String("cache", defaultCacheDir(), `osbuild directory where sources and intermediary os trees are stored`)
}

func progressFlag(cmd *cobra.Command) {
	// TODO: couple this with --verbose
	// When --verbose is set, it should be equivalent to --progress=verbose
	cmd.Flags().String("progress", "auto", "type of progress bar to use (e.g. verbose,term)")
}

func setupBuildCmd() (*cobra.Command, error) {
	buildCmd := &cobra.Command{
		Use:   "build <image-type>",
		Short: "Build the given image-type, e.g. qcow2 (tip: combine with --distro, --arch)",
		Long: "Build the given image-type, e.g. qcow2 (tip: combine with --distro, --arch).\n\n" +
			"This command also supports uploading the image to a cloud provider after building it.\n\n" + uploadAuthHelp,
		RunE:         cmdBuild,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
	}
	buildCmd.Flags().StringArray("with-extra", nil, `include an extra by type:name in the build, globs supported (e.g. --with-extra "sysext:*")`)
	buildCmd.Flags().Bool("with-manifest", false, `export osbuild manifest`)
	buildCmd.Flags().Bool("with-buildlog", false, `export osbuild buildlog`)
	buildCmd.Flags().Bool("with-metrics", false, `print timing information at the end of the build`)
	buildCmd.Flags().String("output-name", "", "set specific output basename")
	buildCmd.Flags().Bool("in-vm", false, `run the osbuild pipeline in a virtual machine`)
	buildCmd.Flags().String("format", "", "Output in a specific format (json)")
	// hide this flag for now, this is only relevant for cockpit-image-builder
	buildCmd.Flags().Bool("with-upload-result", false, `export upload result`)
	if err := buildCmd.Flags().MarkHidden("with-upload-result"); err != nil {
		return nil, err
	}

	if err := manifestFlags(buildCmd); err != nil {
		return nil, err
	}
	// The build command can upload images to the appropriate cloud provider,
	// so it should support the upload options as well
	uploadFlags(buildCmd)

	cacheFlag(buildCmd)
	progressFlag(buildCmd)

	return buildCmd, nil
}

func setupDescribeCmd() *cobra.Command {
	// XXX: add --format=json too?
	describeCmd := &cobra.Command{
		Use:          "describe <image-type>",
		Short:        "Describe the given image-type, e.g. qcow2 (tip: combine with --distro,--arch)",
		RunE:         cmdDescribeImg,
		SilenceUsage: true,
		Args:         cobra.ExactArgs(1),
		Hidden:       false,
		Aliases:      []string{"describe-image"},
	}
	describeCmd.Flags().String("arch", "", `use the different architecture`)
	describeCmd.Flags().String("distro", "", `build manifest for a different distroname (e.g. centos-9)`)
	describeCmd.Flags().Bool("in-vm", false, `run container in a virtual machine`)

	return describeCmd
}

func setupPkgSearchCmd() *cobra.Command {
	pkgSearchCmd := &cobra.Command{
		Use:          "pkgsearch [pkg1 pkg2 ...]",
		Short:        "Search for packages available for the given distro (tip: combine with --distro, --arch, --type)",
		RunE:         cmdPkgSearch,
		SilenceUsage: true,
		Hidden:       true,
	}
	pkgSearchCmd.Flags().String("format", "", "Output in a specific format (json)")
	pkgSearchCmd.Flags().String("distro", "", "Search packages for a specific distro (e.g. centos-9)")
	pkgSearchCmd.Flags().String("arch", "", "Search packages for a specific architecture")
	pkgSearchCmd.Flags().String("type", "", "Narrow search to repos for a specific image type (e.g. qcow2)")
	rpmmdFlag(pkgSearchCmd)

	return pkgSearchCmd
}

func setupDocCmd(rootCmd *cobra.Command) *cobra.Command {
	docCmd := &cobra.Command{
		Use:    "doc <output-dir>",
		Short:  "Generate man pages for this command",
		Hidden: true,
		Args:   cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			header := &doc.GenManHeader{
				Section: "1",
			}
			return doc.GenManTree(rootCmd, header, args[0])
		},
	}
	return docCmd
}

func setupTaskCmd() (*cobra.Command, error) {
	desc := `A task is a single build that can be performed in multiple steps, making it possible to control each step of the build process individually. See the help for each subcommand for details.`
	taskCmd := &cobra.Command{
		Use:          "task",
		Short:        "Create and manage an image build task",
		Long:         desc,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
	}

	taskInitCmd, err := setupTaskInitCmd()
	if err != nil {
		return nil, err
	}
	taskCmd.AddCommand(taskInitCmd)

	taskPrefetchCmd := setupTaskPrefetchCmd()
	taskCmd.AddCommand(taskPrefetchCmd)

	taskBuildCmd := setupTaskBuildCmd()
	taskCmd.AddCommand(taskBuildCmd)

	return taskCmd, nil
}

func setupTaskInitCmd() (*cobra.Command, error) {
	taskInitCmd := &cobra.Command{
		Use:          "init <working directory>",
		Short:        "Initialise a working directory for a multi-step build task with a manifest and related metadata",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         cmdTaskInit,
	}
	if err := manifestFlags(taskInitCmd); err != nil {
		return nil, err
	}

	// The manifest command, like the build command, takes the image type as a
	// positional argument. For task subcommands, we want the only positional
	// argument to be the working directory, so the image-type becomes a
	// required flag instead.
	taskInitCmd.Flags().String("image-type", "", "the type of image to build (see 'list' command)")
	if err := taskInitCmd.MarkFlagRequired("image-type"); err != nil {
		return nil, err
	}

	// Build command options that will be saved to the sidecar (task.json) and
	// used by any other task subcommand that needs them
	taskInitCmd.Flags().StringArray("with-extra", nil, `include an extra by type:name in the build, globs supported (e.g. --with-extra "sysext:*")`)
	taskInitCmd.Flags().Bool("with-buildlog", false, `export osbuild buildlog`)
	taskInitCmd.Flags().Bool("with-metrics", false, `print timing information at the end of the build`)
	taskInitCmd.Flags().String("output-name", "", "set specific output basename")
	taskInitCmd.Flags().Bool("in-vm", false, `run the osbuild pipeline in a virtual machine`)
	return taskInitCmd, nil
}

func setupTaskPrefetchCmd() *cobra.Command {
	taskPrefetchCmd := &cobra.Command{
		Use:          "prefetch <working directory>",
		Short:        "Fetch all sources defined in the manifest in the working directory and prepare the osbuild store for this task",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         cmdTaskPrefetch,
	}
	taskPrefetchCmd.Flags().String("format", "", "Output in a specific format (json)")
	return taskPrefetchCmd
}

func setupTaskBuildCmd() *cobra.Command {
	taskBuildCmd := &cobra.Command{
		Use:          "build-image <working directory>",
		Short:        "Build the image using the manifest and all other resources for this task",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE:         cmdTaskBuild,
	}

	taskBuildCmd.Flags().String("format", "", "Output in a specific format (json)")
	progressFlag(taskBuildCmd)
	return taskBuildCmd
}
