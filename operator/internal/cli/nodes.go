package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/operator/client"
)

func isUnreachable(err error) bool { return errors.Is(err, client.ErrFactoryUnreachable) }

func nodesCommand(opts *options) *cobra.Command {
	c := &cobra.Command{Use: "nodes", Short: "Build and manage nodes via the Factory"}
	c.AddCommand(nodesLs(opts), nodesInspect(opts), nodesMint(opts), nodesRm(opts), nodesDownload(opts))
	return c
}

func nodesLs(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List nodes",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			nodes, err := opts.client().ListNodes(cmd.Context())
			if err != nil {
				return factoryErr(err, opts.addr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeJSONList(w, nodes)
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tLIFECYCLE\tPLATFORM\tARCH\tPROFILE\tONION\tMINTED")
			for _, n := range nodes {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					n.GetId(), lifecycleStr(n), platformStr(n), archStr(n), profileStr(n), n.GetOnionUrl(), n.GetMintedAt())
			}
			return tw.Flush()
		},
	}
}

func nodesInspect(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <id>",
		Short: "Show one node's provisioning record",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			n, err := opts.client().GetNode(cmd.Context(), id)
			if err != nil {
				return nodeErr(err, id, opts.addr)
			}
			w := cmd.OutOrStdout()
			if opts.json {
				return writeJSON(w, n)
			}
			fmt.Fprintf(w, "id:              %s\n", n.GetId())
			fmt.Fprintf(w, "lifecycle:       %s\n", lifecycleStr(n))
			fmt.Fprintf(w, "arch:            %s\n", archStr(n))
			fmt.Fprintf(w, "platform:        %s\n", platformStr(n))
			fmt.Fprintf(w, "profile:         %s\n", profileStr(n))
			fmt.Fprintf(w, "onion:           %s\n", n.GetOnionUrl())
			fmt.Fprintf(w, "mgmt_port:       %d\n", n.GetMgmtPort())
			fmt.Fprintf(w, "minted_at:       %s\n", n.GetMintedAt())
			if n.GetRevokedAt() != "" {
				fmt.Fprintf(w, "revoked_at:      %s\n", n.GetRevokedAt())
			}
			fmt.Fprintf(w, "binary_sha256:   %s\n", n.GetBinarySha256())
			fmt.Fprintf(w, "manifest_sha256: %s\n", n.GetManifestSha256())
			return nil
		},
	}
}

// nodeErr names the id on a not-found, else falls back to factoryErr.
func nodeErr(err error, id, addr string) error {
	if errors.Is(err, client.ErrNotFound) {
		return fmt.Errorf("node %q not found", id)
	}
	return factoryErr(err, addr)
}

func lifecycleStr(n *factoryv1.ProvisioningRecord) string {
	switch n.GetLifecycle() {
	case factoryv1.Lifecycle_LIFECYCLE_REVOKED:
		return "revoked"
	case factoryv1.Lifecycle_LIFECYCLE_ACTIVE:
		return "active"
	default:
		// A correct factory never sends UNSPECIFIED; surface it rather than mask
		// it as active, so a data issue is visible.
		return "unspecified"
	}
}

func archStr(n *factoryv1.ProvisioningRecord) string {
	if n.GetArch() == factoryv1.Arch_ARCH_ARMV6L {
		return "armv6l"
	}
	return "x86_64"
}

func profileStr(n *factoryv1.ProvisioningRecord) string {
	if n.GetProfile() == factoryv1.Profile_PROFILE_DEBUG {
		return "debug"
	}
	return "prod"
}

func nodesMint(opts *options) *cobra.Command {
	var profileFlag, archFlag, osFlag string
	c := &cobra.Command{
		Use:   "mint",
		Short: "Mint a node and stream its build",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profile, err := parseProfile(profileFlag)
			if err != nil {
				return err
			}
			arch, err := parseArch(archFlag)
			if err != nil {
				return err
			}
			platform, err := parsePlatform(osFlag)
			if err != nil {
				return err
			}
			cl := opts.client()
			jobID, nodeID, err := cl.MintNode(cmd.Context(), profile, arch, platform)
			if err != nil {
				return factoryErr(err, opts.addr)
			}
			w := cmd.OutOrStdout()
			fmt.Fprintf(w, "minting node %s (job %s)\n", nodeID, jobID)
			events, wait, err := cl.WatchJob(cmd.Context(), jobID)
			if err != nil {
				return factoryErr(err, opts.addr)
			}
			var succeeded bool
			for ev := range events {
				switch ev.Type {
				case "log":
					fmt.Fprintln(w, ev.Line)
				case "state":
					switch ev.State {
					case "succeeded":
						succeeded = true
						fmt.Fprintln(w, "[succeeded]")
					case "failed":
						return fmt.Errorf("build failed: %s", ev.Error)
					default:
						fmt.Fprintf(w, "[%s]\n", ev.State)
					}
				}
			}
			// The channel closed without a terminal state event. A transport failure left
			// its reason in wait(); surface that rather than the generic message below.
			if err := wait(); err != nil {
				return factoryErr(err, opts.addr)
			}
			if !succeeded {
				return errors.New("build stream ended before completion")
			}
			fmt.Fprintf(w, "node %s built\n", nodeID)
			return nil
		},
	}
	c.Flags().StringVar(&profileFlag, "profile", "prod", "build profile: prod|debug")
	c.Flags().StringVar(&archFlag, "arch", "x86_64", "target arch: x86_64|armv6l")
	c.Flags().StringVar(&osFlag, "os", "linux", "target os: linux")
	return c
}

func parseProfile(s string) (factoryv1.Profile, error) {
	switch s {
	case "prod":
		return factoryv1.Profile_PROFILE_PROD, nil
	case "debug":
		return factoryv1.Profile_PROFILE_DEBUG, nil
	default:
		return 0, fmt.Errorf("invalid --profile %q (want prod|debug)", s)
	}
}

func parseArch(s string) (factoryv1.Arch, error) {
	switch s {
	case "x86_64":
		return factoryv1.Arch_ARCH_X86_64, nil
	case "armv6l":
		return factoryv1.Arch_ARCH_ARMV6L, nil
	default:
		return 0, fmt.Errorf("invalid --arch %q (want x86_64|armv6l)", s)
	}
}

func parsePlatform(s string) (factoryv1.Platform, error) {
	switch s {
	case "linux":
		return factoryv1.Platform_PLATFORM_LINUX, nil
	default:
		return 0, fmt.Errorf("invalid --os %q (want linux)", s)
	}
}

func platformStr(*factoryv1.ProvisioningRecord) string {
	return "linux"
}

func nodesRm(opts *options) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <id>",
		Short: "Revoke (soft-delete) a node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if err := opts.client().DeleteNode(cmd.Context(), id); err != nil {
				return nodeErr(err, id, opts.addr)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "node %s revoked\n", id)
			return nil
		},
	}
}

func nodesDownload(opts *options) *cobra.Command {
	var binary, manifest bool
	var out string
	c := &cobra.Command{
		Use:   "download <id>",
		Short: "Download a node's signed binary or manifest",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if binary == manifest { // both false or both true
				return errors.New("exactly one of --binary or --manifest is required")
			}
			kind := factoryv1.ArtifactKind_ARTIFACT_KIND_BINARY
			if manifest {
				kind = factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST
			}
			rc, err := opts.client().DownloadArtifact(cmd.Context(), id, kind)
			if err != nil {
				return nodeErr(err, id, opts.addr)
			}
			defer rc.Close()
			if out == "" {
				_, err = io.Copy(cmd.OutOrStdout(), rc)
				return err
			}
			f, err := os.Create(out)
			if err != nil {
				return err
			}
			// A failed or rejected download (the digest check fails on the first read)
			// must not leave a truncated artifact behind.
			_, err = io.Copy(f, rc)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				os.Remove(out)
			}
			return err
		},
	}
	c.Flags().BoolVar(&binary, "binary", false, "download the node binary")
	c.Flags().BoolVar(&manifest, "manifest", false, "download manifest.json")
	c.Flags().StringVarP(&out, "output", "o", "", "write to file instead of stdout")
	return c
}

func writeJSON(w io.Writer, n *factoryv1.ProvisioningRecord) error {
	b, err := protojson.Marshal(n)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

func writeJSONList(w io.Writer, nodes []*factoryv1.ProvisioningRecord) error {
	arr := make([]json.RawMessage, 0, len(nodes))
	for _, n := range nodes {
		b, err := protojson.Marshal(n)
		if err != nil {
			return err
		}
		arr = append(arr, b)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(arr)
}
