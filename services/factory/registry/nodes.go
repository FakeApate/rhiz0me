package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
	srv "github.com/fakeapate/rhiz0me/services/factory/registry/internal/server"
)

// nodesCommand groups the offline node tools: list, inspect, build, revoke and
// download, all going straight to the store and builder in-process. They are for
// testing and offline/air-gapped minting, not for use while `serve` is running.
func nodesCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "nodes",
		Short: "Inspect and mint nodes in-process (offline/testing)",
	}
	cmd.AddCommand(nodesLsCommand(), nodesInspectCommand(), nodesBuildCommand(), nodesRevokeCommand(), nodesDownloadCommand())
	return cmd
}

func nodesLsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List minted nodes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			return listNodes(cmd.Context(), store, cfg.DataRoot, cmd.OutOrStdout())
		},
	}
}

// listNodes prints one row per node: id, lifecycle, and the profile/arch/onion read
// from each node's on-disk manifest.json. A node whose manifest can't be read is
// still listed (build fields show "-") so a half-built or tampered node is visible
// rather than hidden.
func listNodes(ctx context.Context, s Store, dataRoot string, w io.Writer) error {
	rows, err := s.ListSince(ctx, 0)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tLIFECYCLE\tPLATFORM\tPROFILE\tARCH\tONION")
	for _, ns := range rows {
		platform, profile, arch, onion := "-", "-", "-", "-"
		if m, err := builder.ReadManifest(filepath.Join(model.NodeDir(dataRoot, ns.ID), builder.ManifestFileName)); err == nil {
			onion = m.OnionURL
			profile = manifestField(m.Profile, builder.ProfileProd)
			arch = manifestField(m.Arch, builder.ArchAMD64)
			platform = manifestField(m.Platform, builder.PlatformLinux)
		}
		lifecycle := ns.Lifecycle
		if lifecycle == "" {
			lifecycle = model.LifecycleActive
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", ns.ID, lifecycle, platform, profile, arch, onion)
	}
	return tw.Flush()
}

// manifestField returns v, or def when v is empty. Additive manifest fields (profile,
// arch) are omitted by older manifests and default to prod / x86_64.
func manifestField(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func nodesInspectCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <id>",
		Short: "Show full detail for one node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			return inspectNode(cmd.Context(), store, args[0], cfg.DataRoot, cmd.OutOrStdout())
		},
	}
}

// inspectNode prints the store row plus the on-disk manifest for one node. It returns
// ErrNotFound (surfaced as a non-zero exit) when no node has the id; a node whose
// manifest can't be read still prints its store fields with the manifest noted as
// unreadable.
func inspectNode(ctx context.Context, s Store, id, dataRoot string, w io.Writer) error {
	node, err := s.Get(ctx, id)
	if err != nil {
		return err // ErrNotFound or a store error
	}
	lifecycle := node.Lifecycle
	if lifecycle == "" {
		lifecycle = model.LifecycleActive
	}
	dir := model.NodeDir(dataRoot, node.ID)
	fmt.Fprintf(w, "ID:              %s\n", node.ID)
	fmt.Fprintf(w, "Lifecycle:       %s\n", lifecycle)
	if node.RevokedAt != "" {
		fmt.Fprintf(w, "Revoked at:      %s\n", node.RevokedAt)
	}
	fmt.Fprintf(w, "Path:            %s\n", dir)
	fmt.Fprintf(w, "Manifest SHA256: %s\n", node.ManifestSHA256)
	m, err := builder.ReadManifest(filepath.Join(dir, builder.ManifestFileName))
	if err != nil {
		fmt.Fprintf(w, "Manifest:        unreadable (%v)\n", err)
		return nil
	}
	fmt.Fprintf(w, "Onion:           %s\n", m.OnionURL)
	fmt.Fprintf(w, "Binary SHA256:   %s\n", m.BinarySHA256)
	fmt.Fprintf(w, "Profile:         %s\n", manifestField(m.Profile, builder.ProfileProd))
	fmt.Fprintf(w, "Platform:        %s\n", manifestField(m.Platform, builder.PlatformLinux))
	fmt.Fprintf(w, "Arch:            %s\n", manifestField(m.Arch, builder.ArchAMD64))
	fmt.Fprintf(w, "Minted at:       %s\n", m.Timestamp)
	return nil
}

func nodesRevokeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <id>",
		Short: "Soft-revoke a node and mark its vault credential revoked",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			return revokeNode(cmd.Context(), store, cfg.AuthDir, args[0], cmd.OutOrStdout())
		},
	}
}

func nodesDownloadCommand() *cobra.Command {
	var (
		binaryOnly   bool
		manifestOnly bool
		outDir       string
	)
	cmd := &cobra.Command{
		Use:   "download <id>",
		Short: "Copy a node's binary and/or manifest out of the data root",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			return downloadNode(cmd.Context(), store, args[0], binaryOnly, manifestOnly, cfg.DataRoot, outDir, cmd.OutOrStdout())
		},
	}
	cmd.Flags().BoolVar(&binaryOnly, "binary", false, "copy only the node binary")
	cmd.Flags().BoolVar(&manifestOnly, "manifest", false, "copy only manifest.json")
	cmd.Flags().StringVarP(&outDir, "output", "o", ".", "destination directory")
	return cmd
}

// downloadNode copies a node's artifacts from its data folder into destDir. With
// neither flag it copies both the binary and the manifest; --binary or --manifest
// narrows it. It applies the RPC download rules: a revoked node, a manifest that
// differs from the Trust DB record, or a binary that differs from the manifest is
// refused. ErrNotFound (non-zero exit) when the id is unknown.
func downloadNode(ctx context.Context, s Store, id string, binaryOnly, manifestOnly bool, dataRoot, destDir string, w io.Writer) error {
	node, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if node.Lifecycle == model.LifecycleRevoked {
		return errors.New("node revoked")
	}
	srcDir := model.NodeDir(dataRoot, node.ID)
	wantBinary := binaryOnly || !manifestOnly
	wantManifest := manifestOnly || !binaryOnly
	// Verify before writing anything so a refusal leaves destDir untouched. The
	// binary check returns the path it hashed, so the copy below moves exactly that
	// artifact whatever the target names it.
	var binPath string
	if wantBinary {
		binPath, err = srv.VerifyBinary(dataRoot, node)
	} else {
		_, err = srv.VerifyManifest(dataRoot, node)
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	if wantBinary {
		dst := filepath.Join(destDir, filepath.Base(binPath))
		if err := builder.CopyFile(binPath, dst, 0o755); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote %s\n", dst)
	}
	if wantManifest {
		dst := filepath.Join(destDir, builder.ManifestFileName)
		if err := builder.CopyFile(filepath.Join(srcDir, builder.ManifestFileName), dst, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(w, "wrote %s\n", dst)
	}
	return nil
}

func nodesBuildCommand() *cobra.Command {
	var (
		profile    string
		arch       string
		osFlag     string
		id         string
		credgen    string
		cargo      string
		noRegister bool
	)
	cmd := &cobra.Command{
		Use:   "build",
		Short: "Mint a node in-process (offline build)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			debug, canonArch, canonPlatform, err := resolveBuildParams(profile, arch, osFlag)
			if err != nil {
				return err
			}
			cfg := LoadConfig()
			// The --credgen/--cargo flags default to their RHIZ0ME_* env value,
			// so an explicit flag overrides the environment; an empty flag keeps the env.
			if credgen != "" {
				cfg.Credgen = credgen
			}
			if cargo != "" {
				cfg.Cargo = cargo
			}
			return buildNode(cmd.Context(), cfg, buildParams{
				Debug:      debug,
				Arch:       canonArch,
				Platform:   canonPlatform,
				ID:         id,
				NoRegister: noRegister,
			}, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&profile, "profile", builder.ProfileProd, "build profile: prod (default) or debug")
	cmd.Flags().StringVar(&arch, "arch", builder.ArchAMD64, "target arch: x86_64 (default) or armv6l")
	cmd.Flags().StringVar(&osFlag, "os", builder.PlatformLinux, "target os: linux (default)")
	cmd.Flags().StringVar(&id, "id", "", "node id and output subfolder (default: a fresh UUID)")
	cmd.Flags().StringVarP(&credgen, "credgen", "k", os.Getenv("RHIZ0ME_CREDGEN"), "path to the credgen executable (env: RHIZ0ME_CREDGEN)")
	cmd.Flags().StringVarP(&cargo, "cargo", "c", os.Getenv("RHIZ0ME_CARGO"), "path to the node Cargo.toml (env: RHIZ0ME_CARGO)")
	cmd.Flags().BoolVar(&noRegister, "no-register", false, "do not record the node in the trust DB (air-gapped mint)")
	return cmd
}

// buildParams are the resolved inputs to a build command.
type buildParams struct {
	Debug      bool
	Arch       string
	Platform   string
	ID         string
	NoRegister bool
}

// resolveBuildParams validates the --profile, --arch and --os flags, returning the
// debug flag, the canonical arch, and the canonical platform. It rejects an unknown
// profile, arch or os, and any unsupported (platform, arch) pair. Pure, testable core
// of build.
func resolveBuildParams(profile, arch, os string) (debug bool, canonArch, canonPlatform string, err error) {
	switch profile {
	case builder.ProfileProd:
		debug = false
	case builder.ProfileDebug:
		debug = true
	default:
		return false, "", "", fmt.Errorf("unknown profile %q (want prod or debug)", profile)
	}
	canonArch, ok := builder.NormalizeArch(arch)
	if !ok {
		return false, "", "", fmt.Errorf("unsupported arch %q", arch)
	}
	canonPlatform, ok = builder.NormalizePlatform(os)
	if !ok {
		return false, "", "", fmt.Errorf("unsupported os %q", os)
	}
	if _, ok := builder.ResolveTarget(canonPlatform, canonArch); !ok {
		return false, "", "", fmt.Errorf("unsupported os/arch %q/%q", canonPlatform, canonArch)
	}
	return debug, canonArch, canonPlatform, nil
}

// buildNode runs the mint pipeline in-process via the builder, streaming cargo output
// to out, then records the node in the trust DB unless NoRegister is set (the
// air-gapped case). It needs the build toolchain on PATH (see `doctor`).
func buildNode(ctx context.Context, cfg Config, p buildParams, out io.Writer) error {
	// credgen and the node Cargo.toml have no default (see LoadConfig): fail with a
	// clear, actionable message rather than letting builder.Build exec an empty path.
	if cfg.Credgen == "" {
		return errors.New("no credgen path: pass --credgen or set RHIZ0ME_CREDGEN")
	}
	if cfg.Cargo == "" {
		return errors.New("no node Cargo.toml path: pass --cargo or set RHIZ0ME_CARGO")
	}
	res, err := builder.Build(ctx, out, builder.Options{
		CredgenExe:    cfg.Credgen,
		CargoManifest: cfg.Cargo,
		OutputDir:     cfg.DataRoot,
		ID:            p.ID,
		Debug:         p.Debug,
		Arch:          p.Arch,
		Platform:      p.Platform,
	})
	if err != nil {
		return err
	}
	if !p.NoRegister {
		store, err := OpenStore(cfg.DBPath)
		if err != nil {
			return err
		}
		defer store.Close()
		if err := store.Create(ctx, Node{ID: res.ID, ManifestSHA256: res.ManifestSHA256}); err != nil {
			return err
		}
	}
	// Deposit last, once the node is recorded, so a failure never leaves a vault entry.
	cred, err := builder.Deposit(cfg.AuthDir, res.Folder, res.ID)
	if err != nil {
		return fmt.Errorf("depositing credential: %w", err)
	}
	if cfg.AuthDir == "" {
		fmt.Fprintf(out, "Access credential: %s (no vault configured; this is the only copy)\n", cred)
	} else {
		fmt.Fprintf(out, "Vault credential:  %s\n", cred)
	}
	return nil
}

// revokeNode soft-revokes a node (flips lifecycle to revoked, keeps the row so the
// seam propagates it) and adds its revocation marker to the shared vault, mirroring the
// DELETE handler: the Tor client's watcher drops the credential of a marked node.
// ErrNotFound is returned (non-zero exit) for an unknown id.
func revokeNode(ctx context.Context, s Store, authDir, id string, w io.Writer) error {
	if err := s.Revoke(ctx, id); err != nil {
		return err
	}
	if err := builder.MarkRevoked(authDir, id); err != nil {
		return fmt.Errorf("node revoked, but its vault revocation marker was not written: %w", err)
	}
	fmt.Fprintf(w, "revoked %s\n", id)
	return nil
}
