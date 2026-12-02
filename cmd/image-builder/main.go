package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/template"

	"github.com/spf13/cobra"

	"go.yaml.in/yaml/v3"

	"github.com/osbuild/image-builder/pkg/arch"
	"github.com/osbuild/image-builder/pkg/bootc"
	"github.com/osbuild/image-builder/pkg/cloud"
	"github.com/osbuild/image-builder/pkg/customizations/subscription"
	"github.com/osbuild/image-builder/pkg/datasizes"
	"github.com/osbuild/image-builder/pkg/disk/partition"
	"github.com/osbuild/image-builder/pkg/distro"
	"github.com/osbuild/image-builder/pkg/distro/defs"
	"github.com/osbuild/image-builder/pkg/imagefilter"
	"github.com/osbuild/image-builder/pkg/manifestgen"
	"github.com/osbuild/image-builder/pkg/olog"
	"github.com/osbuild/image-builder/pkg/osbuild"
	"github.com/osbuild/image-builder/pkg/ostree"
	"github.com/osbuild/image-builder/pkg/progress"
	"github.com/osbuild/image-builder/pkg/rhsm/facts"
	"github.com/osbuild/image-builder/pkg/sbom"

	"github.com/osbuild/image-builder/internal/blueprintload"
	"github.com/osbuild/image-builder/internal/cmdutil"
	"github.com/osbuild/image-builder/pkg/setup"
)

var (
	osStdout         io.Writer = os.Stdout
	osStderr         io.Writer = os.Stderr
	bootcResolveInfo           = bootc.ResolveBootcInfo

	// Extras share the payload pipeline label, so package collection cannot
	// tell a sysext's packages from the image's.
	errSBOMWithExtra = errors.New("--with-sbom cannot be combined with --with-extra")

	// Bootc images are built from a container and do not install their content
	// from the payload package sets.
	errSBOMWithBootc = errors.New("--with-sbom cannot be used with --bootc-ref")

	// OSTree-based images do not install their content from the payload package sets.
	errSBOMWithOSTree = errors.New("--with-sbom cannot be used with an ostree-based image type")
)

// cacheDirForUid returns the cache directory for the given uid.
// When root (uid 0) it uses the system-wide /var/cache path.
// When non-root it follows the XDG Base Directory specification
// and falls back to ~/.cache.
func cacheDirForUid(uid int) string {
	if uid == 0 {
		return "/var/cache/image-builder/store"
	}
	if cacheHome := os.Getenv("XDG_CACHE_HOME"); cacheHome != "" {
		return filepath.Join(cacheHome, "image-builder", "store")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "/var/cache/image-builder/store"
	}
	return filepath.Join(home, ".cache", "image-builder", "store")
}

// defaultCacheDir returns the cache directory for the current user.
func defaultCacheDir() string {
	return cacheDirForUid(os.Getuid())
}

type outputTmplData struct {
	Distribution struct {
		Identifier   string
		Name         string
		MajorVersion int
		MinorVersion int
	}
	Image struct {
		Type string
	}
	Extra struct {
		Type string
		Name string
	}
	Architecture string
}

func outputTmplDataFor(img *imagefilter.Result) outputTmplData {
	id := img.ImgType.Arch().Distro().ID()
	var data outputTmplData
	data.Distribution.Identifier = img.ImgType.Arch().Distro().Name()
	data.Distribution.Name = id.Name
	data.Distribution.MajorVersion = id.MajorVersion
	data.Distribution.MinorVersion = id.MinorVersion
	data.Image.Type = img.ImgType.Name()
	data.Architecture = img.ImgType.Arch().Name()
	return data
}

func expandOutputTmpl(tmplStr string, data outputTmplData) (string, error) {
	if !strings.Contains(tmplStr, "{{") {
		return tmplStr, nil
	}
	tmpl, err := template.New("output").Parse(tmplStr)
	if err != nil {
		return "", fmt.Errorf("invalid output template %q: %w", tmplStr, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("expanding output template %q: %w", tmplStr, err)
	}
	return buf.String(), nil
}

const defaultOutputTmpl = `
{{- .Distribution.Identifier -}}-
{{- .Image.Type -}}-
{{- if .Extra.Name -}}{{- .Extra.Name -}}-{{- end -}}
{{- .Architecture -}}
`

// basenameFor returns the basename for directory and filenames
// for the given imageType. This can be user overriden via userBasename.
func basenameFor(img *imagefilter.Result, userBasename string) (string, error) {
	nameTmpl := defaultOutputTmpl
	if userBasename != "" {
		nameTmpl = userBasename
	}

	result, err := expandOutputTmpl(nameTmpl, outputTmplDataFor(img))
	if err != nil {
		return "", err
	}

	if userBasename != "" {
		// If the user provided a basename that already has the
		// image extension just strip that off. I.e. when
		// we get "foo.qcow2" for a qcow out basename is just
		// "foo". This is mostly for convenience for our users.
		//
		// This code assumes that all our ImgType filesnames have
		// $name.$ext.$extraExt (e.g. disk.qcow2 or disk.raw.xz)
		l := strings.SplitN(img.ImgType.Filename(), ".", 2)
		if len(l) > 1 && l[1] != "" {
			imgExt := fmt.Sprintf(".%s", l[1])
			result = strings.TrimSuffix(result, imgExt)
		}
	}

	return result, nil
}

func resolveOutputDir(outputDir string, img *imagefilter.Result) (string, error) {
	if outputDir == "" {
		return basenameFor(img, "")
	}
	return expandOutputTmpl(outputDir, outputTmplDataFor(img))
}

func cmdSystem(cmd *cobra.Command, args []string) error {
	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}
	switch format {
	case "", "yaml":
		fmt.Fprint(cmd.OutOrStdout(), prettySystemStatus())
	case "json":
		fmt.Fprint(cmd.OutOrStdout(), jsonSystemStatus())
	default:
		return fmt.Errorf("unsupported format %q, supported formats: yaml, json", format)
	}
	return nil
}

func cmdVersion(cmd *cobra.Command, args []string) error {
	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}
	switch format {
	case "", "yaml":
		fmt.Fprint(cmd.OutOrStdout(), prettyVersion())
	case "json":
		fmt.Fprint(cmd.OutOrStdout(), jsonVersion())
	default:
		return fmt.Errorf("unsupported format %q, supported formats: yaml, json", format)
	}
	return nil
}

func cmdBootcInspect(cmd *cobra.Command, args []string) error {
	ref, err := cmd.Flags().GetString("ref")
	if err != nil {
		return err
	}
	variant, err := cmd.Flags().GetString("variant")
	if err != nil {
		return err
	}

	info, err := bootcResolveInfo(ref, variant)
	if err != nil {
		return err
	}

	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}

	switch format {
	case "", "yaml":
		output, err := yaml.Marshal(&info)
		if err != nil {
			return err
		}

		fmt.Fprint(cmd.OutOrStdout(), string(output))
	case "json":
		output, err := json.Marshal(&info)
		if err != nil {
			return err
		}

		fmt.Fprint(cmd.OutOrStdout(), string(output))
	default:
		return fmt.Errorf("unsupported format %q, supported formats: yaml, json", format)
	}

	return nil
}

func cmdBootcVariants(cmd *cobra.Command, args []string) error {
	ref, err := cmd.Flags().GetString("ref")
	if err != nil {
		return err
	}

	variants, err := bootc.ResolveBootcVariants(ref)
	if err != nil {
		return err
	}

	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}

	switch format {
	case "", "text":
		for _, v := range variants {
			fmt.Fprintln(cmd.OutOrStdout(), v)
		}
	case "json":
		output, err := json.Marshal(variants)
		if err != nil {
			return err
		}
		fmt.Fprint(cmd.OutOrStdout(), string(output))
	case "yaml":
		output, err := yaml.Marshal(variants)
		if err != nil {
			return err
		}
		fmt.Fprint(cmd.OutOrStdout(), string(output))
	default:
		return fmt.Errorf("unsupported format %q, supported formats: text, json, yaml", format)
	}

	return nil
}

func cmdListImages(cmd *cobra.Command, args []string) error {
	filter, err := cmd.Flags().GetStringArray("filter")
	if err != nil {
		return err
	}
	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}
	repoDir, err := cmd.Flags().GetString("force-repo-dir")
	if err != nil {
		return err
	}
	extraRepos, err := cmd.Flags().GetStringArray("extra-repo")
	if err != nil {
		return err
	}
	forceDefsDir, err := cmd.Flags().GetString("force-defs-dir")
	if err != nil {
		return err
	}

	return listImages(repoDir, extraRepos, forceDefsDir, format, filter)
}

func ostreeImageOptions(cmd *cobra.Command) (*ostree.ImageOptions, error) {
	imageRef, err := cmd.Flags().GetString("ostree-ref")
	if err != nil {
		return nil, err
	}
	parentRef, err := cmd.Flags().GetString("ostree-parent")
	if err != nil {
		return nil, err
	}
	url, err := cmd.Flags().GetString("ostree-url")
	if err != nil {
		return nil, err
	}
	if imageRef == "" && parentRef == "" && url == "" {
		return nil, nil
	}

	// XXX: how to add RHSM?
	return &ostree.ImageOptions{
		ImageRef:  imageRef,
		ParentRef: parentRef,
		URL:       url,
	}, nil
}

type registrations struct {
	Redhat struct {
		Subscription *subscription.ImageOptions `json:"subscription,omitempty"`
	} `json:"redhat,omitempty"`
}

func subscriptionImageOptions(cmd *cobra.Command) (*subscription.ImageOptions, error) {
	regFilePath, err := cmd.Flags().GetString("registrations")
	if err != nil {
		return nil, err
	}
	if regFilePath == "" {
		return nil, nil
	}

	f, err := os.Open(regFilePath)
	if err != nil {
		return nil, fmt.Errorf("cannot open registrations file: %w", err)
	}
	defer f.Close()

	// XXX: support yaml eventually
	var regs registrations
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&regs); err != nil {
		return nil, fmt.Errorf("cannot parse registrations file: %w", err)
	}
	return regs.Redhat.Subscription, nil
}

type cmdManifestWrapperOptions struct {
	useBootstrapIfNeeded bool
	withSBOM             bool
}

// used in tests
var manifestgenDepsolver manifestgen.DepsolveFunc
var manifestgenContainerResolver manifestgen.ContainerResolverFunc

func getImage(cmd *cobra.Command, imageType string) (*imagefilter.Result, error) {
	repoDir, err := cmd.Flags().GetString("force-repo-dir")
	if err != nil {
		return nil, err
	}
	extraRepos, err := cmd.Flags().GetStringArray("extra-repo")
	if err != nil {
		return nil, err
	}
	forceRepos, err := cmd.Flags().GetStringArray("force-repo")
	if err != nil {
		return nil, err
	}
	archStr, err := cmd.Flags().GetString("arch")
	if err != nil {
		return nil, err
	}
	if archStr == "" {
		archStr = arch.Current().String()
	}
	distroStr, err := cmd.Flags().GetString("distro")
	if err != nil {
		return nil, err
	}
	bootcDefaultFs, err := cmd.Flags().GetString("bootc-default-fs")
	if err != nil {
		return nil, err
	}
	bootcRef, err := cmd.Flags().GetString("bootc-ref")
	if err != nil {
		return nil, err
	}
	if bootcRef != "" && distroStr != "" {
		return nil, fmt.Errorf("cannot use --distro with --bootc-ref")
	}
	bootcTargetRef, err := cmd.Flags().GetString("bootc-target-ref")
	if err != nil {
		return nil, err
	}
	if bootcTargetRef != "" && bootcRef == "" {
		return nil, fmt.Errorf("cannot use --bootc-target-ref without --bootc-ref")
	}
	bootcVariant, err := cmd.Flags().GetString("bootc-variant")
	if err != nil {
		return nil, err
	}
	bootcBuildRef, err := cmd.Flags().GetString("bootc-build-ref")
	if err != nil {
		return nil, err
	}
	forceDefsDir, err := cmd.Flags().GetString("force-defs-dir")
	if err != nil {
		return nil, err
	}

	if bootcVariant != "" && bootcRef == "" {
		return nil, fmt.Errorf("cannot use --bootc-variant without --bootc-ref")
	}

	var img *imagefilter.Result
	if bootcRef != "" {
		// The behavior of anaconda-iso without special mTLS setup is different
		// from bib so instead of introducing subtle incompatibilities just error
		// here
		if imageType == "anaconda-iso" || imageType == "iso" {
			return nil, fmt.Errorf(`image type bootc %q is not supported with image-builder, please consider switching to "bootc-installer" or use bootc-image-builder`, imageType)
		}
		bootcInfo, err := bootc.ResolveBootcInfo(bootcRef, bootcVariant)
		if err != nil {
			return nil, err
		}

		// Log informational message about root filesystem configuration source.
		// disk.yaml always takes priority over --bootc-default-fs and bootc config.
		diskYamlRootFs := bootcInfo.OSInfo.GetDiskYamlRootFs()
		if diskYamlRootFs != "" {
			// XXX: hack, temporary progress bar, the file progress bar cannot be
			// constructed before we have the img. Use the verbose bar, as the terminal
			// bar would be overwritten by the next terminal message before anyone could
			// see it.
			pbar, err := progress.New("verbose", progress.ProgressConfig{})
			if err != nil {
				return nil, err
			}
			if bootcDefaultFs != "" {
				pbar.SetPulseMsgf("Using disk.yaml root filesystem (%s), ignoring --bootc-default-fs (%s)", diskYamlRootFs, bootcDefaultFs)
			} else if bootcInfo.DefaultRootFs != "" {
				pbar.SetPulseMsgf("Using disk.yaml root filesystem (%s), ignoring bootc config (%s)", diskYamlRootFs, bootcInfo.DefaultRootFs)
			} else {
				pbar.SetPulseMsgf("Using disk.yaml root filesystem (%s)", diskYamlRootFs)
			}
		} else if bootcDefaultFs != "" {
			bootcInfo.DefaultRootFs = bootcDefaultFs
		}

		distro, err := defs.NewBootc("bootc", bootcInfo)
		if err != nil {
			return nil, err
		}
		if bootcBuildRef != "" {
			buildBootcInfo, err := bootc.ResolveBootcBuildInfo(bootcBuildRef)
			if err != nil {
				return nil, err
			}
			if err := distro.SetBuildContainer(buildBootcInfo); err != nil {
				return nil, err
			}
		}
		archi, err := distro.GetArch(archStr)
		if err != nil {
			return nil, err
		}
		imgType, err := archi.GetImageType(imageType)
		if err != nil {
			return nil, err
		}
		img = &imagefilter.Result{ImgType: imgType, Repos: nil}
	} else {
		var bpDistroName string
		blueprintPath, err := cmd.Flags().GetString("blueprint")
		if err != nil {
			return nil, err
		}
		if blueprintPath != "" {
			bp, err := blueprintload.Load(blueprintPath)
			if err != nil {
				return nil, err
			}
			bpDistroName = bp.Distro
		}
		distroStr, err = findDistro(distroStr, bpDistroName)
		if err != nil {
			return nil, err
		}
		repoOpts := &repoOptions{
			RepoDir:      repoDir,
			ExtraRepos:   extraRepos,
			ForceRepos:   forceRepos,
			ForceDefsDir: forceDefsDir,
		}
		img, err = getOneImage(distroStr, imageType, archStr, repoOpts)
		if err != nil {
			return nil, err
		}
	}
	withExtras, _ := cmd.Flags().GetStringArray("with-extra")
	if len(img.ImgType.Exports()) > 1 && len(withExtras) == 0 {
		name, _ := basenameFor(img, "")
		return nil, fmt.Errorf("image %q has multiple exports: this is currently unsupported: please report this as a bug", name)
	}
	if len(withExtras) > 0 {
		resolved, err := resolveExtras(withExtras, img.ImgType.Extras())
		if err != nil {
			return nil, err
		}
		if _, _, err := img.ImgType.ExportsWithExtras(resolved); err != nil {
			return nil, err
		}
	}
	return img, err
}

func resolveExtras(patterns []string, available []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, nil
	}
	resolved, invalid := cmdutil.MultiValue(patterns).ResolveArgValues(available)
	if len(invalid) > 0 {
		return nil, fmt.Errorf("unknown extra %q", invalid[0])
	}
	return resolved, nil
}

func generateManifest(pbar progress.ProgressBar, cmd *cobra.Command, args []string, img *imagefilter.Result, wd io.Writer, wrapperOpts *cmdManifestWrapperOptions) (manifestgen.Result, error) {
	if wrapperOpts == nil {
		wrapperOpts = &cmdManifestWrapperOptions{}
	}
	repoDir, err := cmd.Flags().GetString("force-repo-dir")
	if err != nil {
		return manifestgen.Result{}, err
	}
	rpmmdCacheDir, err := cmd.Flags().GetString("rpmmd-cache")
	if err != nil {
		return manifestgen.Result{}, err
	}
	extraRepos, err := cmd.Flags().GetStringArray("extra-repo")
	if err != nil {
		return manifestgen.Result{}, err
	}
	forceRepos, err := cmd.Flags().GetStringArray("force-repo")
	if err != nil {
		return manifestgen.Result{}, err
	}
	distroStr, err := cmd.Flags().GetString("distro")
	if err != nil {
		return manifestgen.Result{}, err
	}
	withRPMList, err := cmd.Flags().GetBool("with-rpmlist")
	if err != nil {
		return manifestgen.Result{}, err
	}
	ignoreWarnings, err := cmd.Flags().GetBool("ignore-warnings")
	if err != nil {
		return manifestgen.Result{}, err
	}
	outputDir, err := cmd.Flags().GetString("output-dir")
	if err != nil {
		return manifestgen.Result{}, err
	}
	ostreeImgOpts, err := ostreeImageOptions(cmd)
	if err != nil {
		return manifestgen.Result{}, err
	}
	useLibrepo, err := cmd.Flags().GetBool("use-librepo")
	if err != nil {
		return manifestgen.Result{}, err
	}
	bootcRemote, err := cmd.Flags().GetBool("bootc-pull-container")
	if err != nil {
		return manifestgen.Result{}, err
	}
	var imageSize datasizes.Size
	err = cmd.Flags().GetText("image-size", &imageSize)
	if err != nil {
		return manifestgen.Result{}, err
	}

	var preview *bool
	// Verify that the flag was actually passed. If it wasn't passed
	// we keep our nil value so that images used the distro-defined
	// value for preview. Otherwise use the provided value so the
	// distro value gets overridden.
	if cmd.Flags().Lookup("preview").Changed {
		value, err := cmd.Flags().GetBool("preview")
		if err != nil {
			return manifestgen.Result{}, err
		}
		preview = &value
	}
	var rpmDownloader osbuild.RpmDownloader
	if useLibrepo {
		rpmDownloader = osbuild.RpmDownloaderLibrepo
	}
	blueprintPath, err := cmd.Flags().GetString("blueprint")
	if err != nil {
		return manifestgen.Result{}, err
	}
	var customSeed *int64
	if cmd.Flags().Changed("seed") {
		seedFlagVal, err := cmd.Flags().GetInt64("seed")
		if err != nil {
			return manifestgen.Result{}, err
		}
		customSeed = &seedFlagVal
	}
	subscription, err := subscriptionImageOptions(cmd)
	if err != nil {
		return manifestgen.Result{}, err
	}
	bootcRef, err := cmd.Flags().GetString("bootc-ref")
	if err != nil {
		return manifestgen.Result{}, err
	}
	if bootcRef != "" && distroStr != "" {
		return manifestgen.Result{}, fmt.Errorf("cannot use --distro with --bootc-ref")
	}
	bootcTargetRef, err := cmd.Flags().GetString("bootc-target-ref")
	if err != nil {
		return nil, err
	}
	bootcInstallerPayloadRef, err := cmd.Flags().GetString("bootc-installer-payload-ref")
	if err != nil {
		return manifestgen.Result{}, err
	}
	bootcOmitDefaultKernelArgs, err := cmd.Flags().GetBool("bootc-no-default-kernel-args")
	if err != nil {
		return manifestgen.Result{}, err
	}

	// no error check here as this is (deliberately) not defined on
	// "manifest" (if "images" learn to set the output filename in
	// manifests we would change this
	outputFilename, _ := cmd.Flags().GetString("output-name")

	bp, err := blueprintload.Load(blueprintPath)
	if err != nil {
		return manifestgen.Result{}, err
	}
	partitioningMode, err := bp.Customizations.GetPartitioningMode()
	if err != nil {
		return nil, err
	}
	if bootcRef == "" {
		distroStr = img.ImgType.Arch().Distro().Name()
	} else {
		distroStr = "bootc-based"
		// XXX: hack to skip repo loading for the bootc image.
		// We need to add a SkipRepositories or similar to
		// manifestgen instead to make this clean
		forceRepos = []string{"https://example.com/not-used"}
	}

	imgTypeStr := args[0]
	pbar.SetPulseMsgf("Manifest generation step")
	pbar.SetMessagef("Building manifest for %s-%s", distroStr, imgTypeStr)

	mgOptions := manifestgen.Options{
		Cachedir:               rpmmdCacheDir,
		CustomSeed:             customSeed,
		RpmDownloader:          rpmDownloader,
		DepsolveWarningsOutput: wd,
		Depsolve:               manifestgenDepsolver,
		ContainerResolver:      manifestgenContainerResolver,
	}

	mgOptions.UseBootstrapContainer = wrapperOpts.useBootstrapIfNeeded && (img.ImgType.Arch().Name() != arch.Current().String())
	mgOptions.SBOMPackages = wrapperOpts.withSBOM
	if mgOptions.UseBootstrapContainer {
		fmt.Fprintf(os.Stderr, "WARNING: using experimental cross-architecture building to build %q\n", img.ImgType.Arch().Name())
	}

	repos, err := newRepoRegistry(repoDir, extraRepos)
	if err != nil {
		return manifestgen.Result{}, err
	}

	imgBasename, err := basenameFor(img, outputFilename)
	if err != nil {
		return manifestgen.Result{}, err
	}

	imgOutputDir, err := resolveOutputDir(outputDir, img)
	if err != nil {
		return manifestgen.Result{}, err
	}

	if withRPMList {
		mgOptions.RPMListWriter = initRPMListWriter(imgBasename, imgOutputDir)
	}

	if len(forceRepos) > 0 {
		forcedRepos, err := parseRepoURLs(forceRepos, "forced")
		if err != nil {
			return manifestgen.Result{}, err
		}
		mgOptions.OverrideRepos = forcedRepos
	}
	if ignoreWarnings {
		mgOptions.WarningsOutput = os.Stderr
	}

	mg, err := manifestgen.New(repos, &mgOptions)
	if err != nil {
		return manifestgen.Result{}, err
	}

	imgOpts := &distro.ImageOptions{
		Facts:            &facts.ImageOptions{APIType: facts.IBCLI_APITYPE},
		OSTree:           ostreeImgOpts,
		Subscription:     subscription,
		Size:             imageSize.Uint64(),
		PartitioningMode: partition.PartitioningMode(partitioningMode),
		Bootc: &distro.BootcImageOptions{
			TargetRef:                bootcTargetRef,
			InstallerPayloadRef:      bootcInstallerPayloadRef,
			OmitDefaultKernelArgs:    bootcOmitDefaultKernelArgs,
			UseRemoteContainerSource: bootcRemote,
		},
		Preview: preview,
	}

	result, err := mg.Generate(bp, img.ImgType, imgOpts)
	if err != nil {
		return manifestgen.Result{}, err
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, result.Manifest, "", "    "); err != nil {
		return manifestgen.Result{}, err
	}

	result.Manifest = append(pretty.Bytes(), '\n')
	return result, nil
}

func cmdManifest(cmd *cobra.Command, args []string) error {
	pbar, err := progress.New("", progress.ProgressConfig{})
	if err != nil {
		return err
	}
	img, err := getImage(cmd, args[0])
	if err != nil {
		return err
	}
	opts := &cmdManifestWrapperOptions{
		useBootstrapIfNeeded: true,
	}
	result, err := generateManifest(pbar, cmd, args, img, io.Discard, opts)
	if err != nil {
		return err
	}
	_, err = osStdout.Write(result.Manifest)
	return err
}

func progressFromCmd(cmd *cobra.Command, conf progress.ProgressConfig) (progress.ProgressBar, error) {
	progressType, err := cmd.Flags().GetString("progress")
	if err != nil {
		return nil, err
	}
	verbose, err := cmd.Flags().GetBool("verbose")
	if err != nil {
		return nil, err
	}
	if progressType == "auto" && verbose {
		progressType = "verbose"
	}

	return progress.New(progressType, conf)
}

func cmdBuild(cmd *cobra.Command, args []string) error {
	cacheDir, err := cmd.Flags().GetString("cache")
	if err != nil {
		return err
	}
	outputDir, err := cmd.Flags().GetString("output-dir")
	if err != nil {
		return err
	}
	outputBasename, err := cmd.Flags().GetString("output-name")
	if err != nil {
		return err
	}
	withExtraPatterns, err := cmd.Flags().GetStringArray("with-extra")
	if err != nil {
		return err
	}
	withManifest, err := cmd.Flags().GetBool("with-manifest")
	if err != nil {
		return err
	}
	withSBOM, err := cmd.Flags().GetBool("with-sbom")
	if err != nil {
		return err
	}
	bootcRef, err := cmd.Flags().GetString("bootc-ref")
	if err != nil {
		return err
	}
	if withSBOM && len(withExtraPatterns) > 0 {
		return errSBOMWithExtra
	}
	if withSBOM && bootcRef != "" {
		return errSBOMWithBootc
	}
	img, err := getImage(cmd, args[0])
	if err != nil {
		return err
	}
	if withSBOM && img.ImgType.OSTreeRef() != "" {
		return errSBOMWithOSTree
	}
	withBuildlog, err := cmd.Flags().GetBool("with-buildlog")
	if err != nil {
		return err
	}
	withUploadResult, err := cmd.Flags().GetBool("with-upload-result")
	if err != nil {
		return err
	}
	withMetrics, err := cmd.Flags().GetBool("with-metrics")
	if err != nil {
		return err
	}
	runInVm, err := cmd.Flags().GetBool("in-vm")
	if err != nil {
		return err
	}
	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}
	// Fail early if the cache directory is not writable, instead of
	// waiting for osbuild to fail after slow manifest generation.
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("cannot create cache directory %q: %w\nHint: use --cache to specify a writable path", cacheDir, err)
	}

	// Setup osbuild environment if running in a container
	if setup.IsContainer() {
		if err := setup.EnsureEnvironment(cacheDir, runInVm); err != nil {
			return fmt.Errorf("entrypoint setup failed: %w", err)
		}
	}

	withExtras, err := resolveExtras(withExtraPatterns, img.ImgType.Extras())
	if err != nil {
		return err
	}
	// Ensure the output directory exists before (file) progress starts.
	outputDir, err = resolveOutputDir(outputDir, img)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("cannot create output base directory %s: %w", outputDir, err)
	}

	basename, err := basenameFor(img, outputBasename)
	if err != nil {
		return err
	}

	pbar, err := progressFromCmd(cmd, progress.ProgressConfig{
		FilePath: filepath.Join(outputDir, fmt.Sprintf("%s.progress", basename)),
		WithMsg:  true,
	})
	if err != nil {
		return err
	}

	pbar.Start()
	defer pbar.Stop()
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		pbar.Stop()
	}()

	opts := &cmdManifestWrapperOptions{
		useBootstrapIfNeeded: true,
		withSBOM:             withSBOM,
	}

	// We discard any warnings from the depsolver until we figure out a better
	// idea (likely in manifestgen)
	result, err := generateManifest(pbar, cmd, args, img, io.Discard, opts)
	if err != nil {
		return err
	}

	bootMode := img.ImgType.BootMode()
	uploader, err := uploaderFor(cmd, img.ImgType.Name(), img.ImgType.Arch().Name(), &bootMode, "")
	if errors.Is(err, ErrUploadTypeUnsupported) || errors.Is(err, ErrUploadConfigNotProvided) {
		err = nil
	}

	if err != nil {
		return err
	}

	if uploader != nil {
		pbar.SetPulseMsgf("Checking cloud access")
		if err := uploaderCheckWithProgress(pbar, uploader); err != nil {
			return err
		}
	}

	buildOpts := &buildOptions{
		OutputDir:      outputDir,
		OutputBasename: outputBasename,
		StoreDir:       cacheDir,
		WriteManifest:  withManifest,
		WriteBuildlog:  withBuildlog,
		Metrics:        withMetrics,
		JSONOutput:     format == "json",
		WithExtras:     withExtras,
	}
	if runInVm {
		buildOpts.InVm = []string{"image"}
	}
	pbar.SetPulseMsgf("Image building step")
	outputPaths, err := buildImage(pbar, img, result.Manifest, buildOpts)
	if err != nil {
		return err
	}
	pbar.Stop()
	for _, p := range outputPaths {
		fmt.Fprintf(osStdout, "Image build successful: %s\n", p)
	}
	imagePath := outputPaths[0]
	if withSBOM {
		if err := writeImageSBOM(outputDir, basename, outputPaths, result.Packages); err != nil {
			return err
		}
	}

	pbar, err = progressFromCmd(cmd, progress.ProgressConfig{
		FilePath: filepath.Join(outputDir, fmt.Sprintf("%s.progress", basename)),
		Bytes:    true,
		Speed:    true,
	})
	if err != nil {
		return err
	}
	// Default upload result to write out in case no uploader was specified
	uploadResult := &cloud.UploadResult{
		Provider: "LocalPath",
		ImageID:  imagePath,
	}
	if uploader != nil {
		pbar.Start()
		pbar.SetPulseMsgf("Uploading")
		// XXX: integrate better into the progress, see bib
		uploadResult, err = uploadImageWithProgress(uploader, pbar, imagePath)
		if err != nil {
			return err
		}
		pbar.Stop()
	}
	if withUploadResult {
		p := filepath.Join(outputDir, fmt.Sprintf("%s.upload-result", basename))
		data, err := json.Marshal(uploadResult)
		if err != nil {
			return err
		}
		// #nosec: G306
		if err := os.WriteFile(p, data, 0640); err != nil {
			return err
		}
	}

	return nil
}

func cmdDescribeImg(cmd *cobra.Command, args []string) error {
	// XXX: boilderplate identical to cmdManifest() above
	repoDir, err := cmd.Flags().GetString("force-repo-dir")
	if err != nil {
		return err
	}
	distroStr, err := cmd.Flags().GetString("distro")
	if err != nil {
		return err
	}
	archStr, err := cmd.Flags().GetString("arch")
	if err != nil {
		return err
	}
	if archStr == "" {
		archStr = arch.Current().String()
	}
	forceDefsDir, err := cmd.Flags().GetString("force-defs-dir")
	if err != nil {
		return err
	}

	distroStr, err = findDistro(distroStr, "")
	if err != nil {
		return err
	}

	imgTypeStr := args[0]
	res, err := getOneImage(distroStr, imgTypeStr, archStr, &repoOptions{RepoDir: repoDir, ForceDefsDir: forceDefsDir})
	if err != nil {
		return err
	}

	return describeImage(res, osStdout)
}

// Returns nil if we can write to the given directory.
// The path must exist and be a directory.
func checkPathRW(path string) error {
	if pathstat, err := os.Stat(path); err != nil { // return on any error, not just not-exist
		return err
	} else if !pathstat.IsDir() {
		return fmt.Errorf("%q already exists and is not a directory", path)
	}

	checkfilepath := filepath.Join(path, ".image-builder-write-check")
	checkfile, err := os.Create(checkfilepath)
	if err != nil {
		return err
	}
	defer func() {
		if err := checkfile.Close(); err != nil {
			olog.Printf("error closing write-check file %q: %s", checkfilepath, err)
		}
		if err := os.Remove(checkfilepath); err != nil {
			olog.Printf("error deleting write-check file %q: %s", checkfilepath, err)
		}
	}()

	return nil
}

type taskInfo struct {
	// Names of pipelines to export when building along with the desired file
	// or directory name for the artifact of each pipeline
	Exports map[string]string `json:"exports"`

	// Template for the names of output artifacts (image, extras, buildlog,
	// metrics, etc)
	OutputBasename string `json:"basename"`

	// Write the log output from the build to a file
	Buildlog bool `json:"buildlog"`

	// SBOM writes an SPDX document next to the built image.
	SBOM bool `json:"sbom"`

	// Print timing information at the end of the build
	Metrics bool `json:"metrics"`

	// Run the osbuild pipeline in a virtual machine
	InVM bool `json:"invm"`

	// The version of Image Builder that created the task
	ImageBuilderVersion string `json:"image_builder_version"`

	// The VCS revision of Image Builder that created the task
	ImageBuilderCommit string `json:"image_builder_commit"`
}

func resolveTaskManifestName(outputdir, basename string) string {
	filename := fmt.Sprintf("%s.manifest.json", basename)
	return filepath.Join(outputdir, filename)
}

func cmdTaskInit(cmd *cobra.Command, args []string) error {
	workdir := args[0]
	// create the working directory immediately
	if err := os.MkdirAll(workdir, 0o770); err != nil {
		return fmt.Errorf("failed creating working directory %q: %w", workdir, err)
	}

	// but error out if it's not writeable
	if err := checkPathRW(workdir); err != nil {
		return fmt.Errorf("read-write check on %q failed: %w", workdir, err)
	}

	imgType, err := cmd.Flags().GetString("image-type")
	if err != nil {
		return err
	}
	withSBOM, err := cmd.Flags().GetBool("with-sbom")
	if err != nil {
		return err
	}
	withExtraPatterns, err := cmd.Flags().GetStringArray("with-extra")
	if err != nil {
		return err
	}
	bootcRef, err := cmd.Flags().GetString("bootc-ref")
	if err != nil {
		return err
	}
	if withSBOM && len(withExtraPatterns) > 0 {
		return errSBOMWithExtra
	}
	if withSBOM && bootcRef != "" {
		return errSBOMWithBootc
	}

	img, err := getImage(cmd, imgType)
	if err != nil {
		return err
	}
	if withSBOM && img.ImgType.OSTreeRef() != "" {
		return errSBOMWithOSTree
	}
	opts := &cmdManifestWrapperOptions{
		// NOTE: The multi-step build feature is intended for build systems
		// that need to separate actions which require network access
		// (depsolving, downloading) from actions that should be isolated
		// (building). Only the build step needs to run on a host with the same
		// architecture as the target image. The init and fetch steps can be
		// run on any architecture. We shouldn't assume that the build will be
		// run on the same architecture as the manifest generation. We disable
		// the cross-architecture bootstrapping here for this reason. This
		// means that cross-architecture builds with a bootstrap buildroot
		// isn't supported when using tasks, but since it's an experimental
		// feature, this is preferable.
		// If we want to add support for this in the future, we will need a new
		// way (a separate CLI option perhaps) for the user to enable it.
		useBootstrapIfNeeded: false,
		withSBOM:             withSBOM,
	}
	pbar, err := progress.New("", progress.ProgressConfig{})
	if err != nil {
		return err
	}

	// This is ugly and wrong but the generateManifest() function reads cmd
	// flags directly. Until we refactor these functions to not rely on cobra
	// data structures, this is how we need to do it.
	if err := cmd.Flags().Set("output-dir", workdir); err != nil {
		return fmt.Errorf("failed to set output directory for manifest generator: %w", err)
	}

	// Same as above: It reads the first element of the third argument
	// (args[0]) to get the image type name.
	result, err := generateManifest(pbar, cmd, []string{imgType}, img, io.Discard, opts)
	if err != nil {
		return err
	}
	if withSBOM {
		if err := writeTaskSBOMContents(workdir, result.Packages); err != nil {
			return err
		}
	}

	extraExports, err := resolveExtras(withExtraPatterns, img.ImgType.Extras())
	if err != nil {
		return err
	}

	userBasename, err := cmd.Flags().GetString("output-name")
	if err != nil {
		return err
	}

	writeBuildlog, err := cmd.Flags().GetBool("with-buildlog")
	if err != nil {
		return err
	}

	writeMetrics, err := cmd.Flags().GetBool("with-metrics")
	if err != nil {
		return err
	}

	invm, err := cmd.Flags().GetBool("in-vm")
	if err != nil {
		return err
	}

	imgBasename, err := basenameFor(img, userBasename)
	if err != nil {
		return err
	}

	exports := slices.Clone(img.ImgType.Exports())

	var extraRefs map[string]distro.ExtraRef
	if len(extraExports) > 0 {
		var err error
		exports, extraRefs, err = img.ImgType.ExportsWithExtras(extraExports)
		if err != nil {
			return err
		}
	}

	exportFilenames, err := resolveExportFilenames(img, exports, userBasename, imgBasename, extraRefs)
	if err != nil {
		return err
	}

	ibVersion := readVersionInfo().ImageBuilder

	taskInfoPath := filepath.Join(workdir, "task.json")
	ti := taskInfo{
		Exports:             exportFilenames,
		OutputBasename:      imgBasename,
		Buildlog:            writeBuildlog,
		SBOM:                withSBOM,
		Metrics:             writeMetrics,
		InVM:                invm,
		ImageBuilderVersion: ibVersion.Version,
		ImageBuilderCommit:  ibVersion.Commit,
	}
	tijson, err := json.Marshal(ti)
	if err != nil {
		return err
	}
	if err := os.WriteFile(taskInfoPath, tijson, 0o600); err != nil {
		return err
	}

	manifestPath := resolveTaskManifestName(workdir, imgBasename)
	if err := os.WriteFile(manifestPath, result.Manifest, 0o600); err != nil {
		return err
	}

	return nil
}

func cmdTaskPrefetch(cmd *cobra.Command, args []string) error {
	workdir := args[0]

	task, err := readTaskInfo(workdir)
	if err != nil {
		return err
	}
	if err := checkTaskVersion(task); err != nil {
		return fmt.Errorf("incompatible task version: %w", err)
	}

	manifestPath := resolveTaskManifestName(workdir, task.OutputBasename)

	// Fail early if the manifest isn't readable.
	mf, err := os.ReadFile(manifestPath)
	if errors.Is(err, fs.ErrNotExist) {
		parentCmd := cmd.Parent()
		return fmt.Errorf("manifest not found in %q: see '%s init --help'", manifestPath, parentCmd.CommandPath())
	}
	if err != nil {
		return fmt.Errorf("failed to read manifest at %q: %w", manifestPath, err)
	}

	cachedir := filepath.Join(workdir, "cache")

	// Fail early if the cache directory is not writable, instead of
	// waiting for osbuild to fail after slow manifest generation.
	if err := os.MkdirAll(cachedir, 0o755); err != nil {
		return fmt.Errorf("cannot create cache directory %q: %w", cachedir, err)
	}

	// NOTE: we can't support the 'progress' option here yet because that also
	// supports the file progress, which requires an output directory, and
	// output directory isn't supported by the prefetch command. We can add the
	// 'progress' flag to this subcommand after we've unified the behaviour of
	// the two flags, either by adding an output directory or filename whenever
	// 'progress' is supported, or by producing an error when 'progress=file'
	// but for whatever reason that option isn't supported.
	progressType := "auto"
	if verbose, err := cmd.Flags().GetBool("verbose"); err != nil {
		return err
	} else if verbose {
		progressType = "verbose"
	}

	var jsonFmt bool
	if format, err := cmd.Flags().GetString("format"); err != nil {
		return err
	} else if format == "json" {
		jsonFmt = true
		progressType = "verbose" // disable progress, otherwise we don't get json output
	}

	pbar, err := progress.New(progressType, progress.ProgressConfig{WithMsg: true})
	if err != nil {
		// this should never happen
		return fmt.Errorf("cannot create progress bar: %w", err)
	}

	pbar.Start()
	defer pbar.Stop()
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		pbar.Stop()
	}()

	pbar.SetPulseMsgf("Downloading sources")
	opts := progress.OSBuildOptions{
		StoreDir:   cachedir,
		JSONOutput: jsonFmt,
	}
	return progress.RunOSBuild(pbar, mf, nil, &opts)
}

func cmdTaskBuild(cmd *cobra.Command, args []string) error {
	taskdir := args[0]

	task, err := readTaskInfo(taskdir)
	if err != nil {
		return err
	}
	if err := checkTaskVersion(task); err != nil {
		return fmt.Errorf("incompatible task version: %w", err)
	}

	manifestPath := resolveTaskManifestName(taskdir, task.OutputBasename)
	manifest, err := os.ReadFile(manifestPath)
	if errors.Is(err, fs.ErrNotExist) {
		parentCmd := cmd.Parent()
		return fmt.Errorf("manifest not found at %q: see '%s init --help'", manifestPath, parentCmd.CommandPath())
	}
	if err != nil {
		return fmt.Errorf("failed to read manifest at %q: %w", manifestPath, err)
	}

	cachedir := filepath.Join(taskdir, "cache")

	format, err := cmd.Flags().GetString("format")
	if err != nil {
		return err
	}

	pbar, err := progressFromCmd(cmd, progress.ProgressConfig{
		FilePath: filepath.Join(taskdir, fmt.Sprintf("%s.progress", task.OutputBasename)),
		WithMsg:  true,
	})
	if err != nil {
		return err
	}

	pbar.Start()
	defer pbar.Stop()
	go func() {
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt, syscall.SIGTERM)
		<-c
		pbar.Stop()
	}()

	pbar.SetPulseMsgf("Image building step")
	buildOpts := &progress.OSBuildOptions{
		OutputDir:  taskdir,
		StoreDir:   cachedir,
		JSONOutput: format == "json",

		Metrics: task.Metrics,
	}
	if task.InVM {
		// NOTE: Bad magic string!
		// Add properties to pipelines and/or image types that specify which
		// pipelines need to run in VMs when the option is set
		buildOpts.InVm = []string{"image"}
	}
	exports := []string{}
	for name := range task.Exports {
		exports = append(exports, name)
	}
	var packages []sbom.Package
	if task.SBOM {
		packages, err = readTaskSBOMContents(taskdir)
		if err != nil {
			return err
		}
	}

	if task.Buildlog {
		buildLogWriter, err := openBuildLogWriter(taskdir, task.OutputBasename)
		if err != nil {
			return err
		}
		defer buildLogWriter.Close()
		buildOpts.BuildLog = buildLogWriter
	}

	if err := progress.RunOSBuild(pbar, manifest, exports, buildOpts); err != nil {
		return err
	}

	outputPaths, err := renameExports(exports, taskdir, task.Exports)
	if err != nil {
		return err
	}

	if !task.SBOM {
		return nil
	}
	return writeImageSBOM(taskdir, task.OutputBasename, outputPaths, packages)
}

func readTaskInfo(workdir string) (taskInfo, error) {
	taskInfoPath := filepath.Join(workdir, "task.json")
	tijson, err := os.ReadFile(taskInfoPath)
	if errors.Is(err, fs.ErrNotExist) {
		return taskInfo{}, fmt.Errorf("task info not found at %q: see 'image-builder task init --help'", taskInfoPath)
	}
	if err != nil {
		return taskInfo{}, fmt.Errorf("failed to read task info at %q: %w", taskInfoPath, err)
	}

	var task taskInfo
	if err := json.Unmarshal(tijson, &task); err != nil {
		return taskInfo{}, err
	}

	return task, nil
}

func checkTaskVersion(task taskInfo) error {
	ibVersion := readVersionInfo().ImageBuilder

	if ibVersion.Version != task.ImageBuilderVersion ||
		ibVersion.Commit != task.ImageBuilderCommit {
		return fmt.Errorf("using version %s (%s) but task was created by %s (%s)\ntasks must be processed by the same image-builder version that created them", ibVersion.Version, ibVersion.Commit, task.ImageBuilderVersion, task.ImageBuilderCommit)
	}

	return nil
}

func initRPMListWriter(rpmBasename, rpmDir string) manifestgen.RPMListWriterFunc {
	return func(filename string, content io.Reader) error {
		filename = fmt.Sprintf("%s.%s", rpmBasename, filename)
		return fileWriter(rpmDir, filename, content)
	}
}

func run() error {
	// Initialize console logger (stderr, no prefix)
	log.SetFlags(0)
	memProfileResetForProcessStart()

	rootCmd, err := setupRootCmd()
	if err != nil {
		return err
	}

	execErr := rootCmd.Execute()
	if flushErr := memProfileFlush(); flushErr != nil {
		return errors.Join(execErr, flushErr)
	}
	return execErr
}

func main() {
	var err error
	// we are a multi-call binary and behave differently when
	// called as "bootc-image-builder"
	if strings.HasSuffix(os.Args[0], "bootc-image-builder") {
		err = bibRun()
	} else {
		err = run()
	}
	if err != nil {
		log.Fatalf("error: %s\n", err)
	}
}
