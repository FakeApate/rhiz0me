package registry

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/fakeapate/rhiz0me/mtls"
)

var errOperatorNotFound = errors.New("operator not found")

var operatorNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// operatorBuilder compiles the operator in src into out for arch. work is the 0700 temp
// dir holding minted.go and overlay.json.
type operatorBuilder func(ctx context.Context, src, out, arch, work string) error

type operatorAuditor interface {
	AuditOperator(ctx context.Context, name, action, detail string) error
}

type mintOptions struct {
	Name, Arch, OutDir, FactoryAddr, MonitorAddr, Src string
}

// operatorBuildCmd builds the operator with minted.go overlaid. The identity travels only
// through the overlay file in work, never through arguments or environment.
func operatorBuildCmd(ctx context.Context, src, out, arch, work string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-ldflags", "-s -w",
		"-overlay", filepath.Join(work, "overlay.json"), "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch,
		"GOCACHE="+filepath.Join(work, "cache"), "GOTMPDIR="+filepath.Join(work, "tmp"))
	return cmd
}

func defaultOperatorBuilder(ctx context.Context, src, out, arch, work string) error {
	if err := os.MkdirAll(filepath.Join(work, "tmp"), 0o700); err != nil {
		return err
	}
	cmd := operatorBuildCmd(ctx, src, out, arch, work)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build operator: %w: %s", err, b)
	}
	return nil
}

func mintOperator(ctx context.Context, a operatorAuditor, cfg Config, o mintOptions, build operatorBuilder, w io.Writer) error {
	if !operatorNameRe.MatchString(o.Name) || o.Name == "factory" || o.Name == "monitor" {
		return fmt.Errorf("invalid operator name %q: want [a-z0-9][a-z0-9-]{0,31}, not factory or monitor", o.Name)
	}
	if o.Arch != "amd64" && o.Arch != "arm64" {
		return fmt.Errorf("unsupported --arch %q: want amd64 or arm64", o.Arch)
	}
	for _, a := range []string{o.FactoryAddr, o.MonitorAddr} {
		if !strings.HasPrefix(a, "https://") {
			return fmt.Errorf("address %q must start with https://", a)
		}
	}
	existing, err := mtls.ReadPins(operatorsPath(cfg))
	if err != nil {
		return err
	}
	if _, dup := existing[o.Name]; dup {
		return fmt.Errorf("operator %q already exists", o.Name)
	}
	fpin, err := mtls.ReadPins(filepath.Join(cfg.PubDir, "factory.pub"))
	if err != nil {
		return err
	}
	mpin, err := mtls.ReadPins(cfg.MonitorPub)
	if err != nil {
		return err
	}
	fpub, mpub := fpin["factory"], mpin["monitor"]
	if fpub == nil || mpub == nil {
		return errors.New("factory.pub or monitor.pub is missing; start the stack first")
	}

	work, err := os.MkdirTemp("", "operator-mint-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	enc := base64.StdEncoding.EncodeToString
	minted := fmt.Sprintf("package identity\n\nconst (\n\tmintedName = %q\n\tmintedKey = %q\n\tmintedFactoryPub = %q\n\tmintedMonitorPub = %q\n\tmintedFactoryAddr = %q\n\tmintedMonitorAddr = %q\n)\n",
		o.Name, enc(priv), enc(fpub), enc(mpub), o.FactoryAddr, o.MonitorAddr)
	if err := os.WriteFile(filepath.Join(work, "minted.go"), []byte(minted), 0o600); err != nil {
		return err
	}
	src, err := filepath.Abs(o.Src)
	if err != nil {
		return err
	}
	overlay, err := json.Marshal(map[string]map[string]string{"Replace": {
		filepath.Join(src, "internal", "identity", "minted.go"): filepath.Join(work, "minted.go"),
	}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "overlay.json"), overlay, 0o600); err != nil {
		return err
	}

	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return err
	}
	bin := filepath.Join(o.OutDir, fmt.Sprintf("operatorctl-%s-linux-%s", o.Name, o.Arch))
	sum := bin + ".sha256"
	cleanup := func() { os.Remove(bin); os.Remove(sum) }
	if err := build(ctx, src, bin, o.Arch, work); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(bin, 0o755); err != nil {
		cleanup()
		return err
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		cleanup()
		return err
	}
	h := sha256.Sum256(data)
	if err := os.WriteFile(sum, []byte(hex.EncodeToString(h[:])+"  "+filepath.Base(bin)+"\n"), 0o644); err != nil {
		cleanup()
		return err
	}
	pin := mtls.FormatPin(o.Name, pub)
	if err := a.AuditOperator(ctx, o.Name, "operator_minted", pin); err != nil {
		cleanup()
		return err
	}
	if err := rewriteOperators(operatorsPath(cfg), func(lines []string) ([]string, bool) {
		return append(lines, pin), true
	}); err != nil {
		cleanup()
		return err
	}
	fmt.Fprintln(w, bin)
	fmt.Fprintln(w, sum)
	return nil
}

// rewriteOperators applies edit to the pin lines and replaces the file atomically; the
// Factory and Monitor re-read it constantly, so it is never truncated in place.
func rewriteOperators(path string, edit func([]string) ([]string, bool)) error {
	// An exclusive lock serializes concurrent mint and revoke so neither loses the other's edit.
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(path), "operators.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close() // closing releases the flock
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	var lines []string
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	lines, ok := edit(lines)
	if !ok {
		return errOperatorNotFound
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".operators-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	text := strings.Join(lines, "\n")
	if text != "" {
		text += "\n"
	}
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func revokeOperator(ctx context.Context, a operatorAuditor, cfg Config, name string) error {
	err := rewriteOperators(operatorsPath(cfg), func(lines []string) ([]string, bool) {
		var keep []string
		found := false
		for _, l := range lines {
			if n, _, _ := strings.Cut(strings.TrimSpace(l), " "); n == name {
				found = true
				continue
			}
			keep = append(keep, l)
		}
		return keep, found
	})
	if errors.Is(err, errOperatorNotFound) {
		return fmt.Errorf("unknown operator %q", name)
	}
	if err != nil {
		return err
	}
	return a.AuditOperator(ctx, name, "operator_revoked", "")
}

func listOperators(cfg Config, w io.Writer) error {
	pins, err := mtls.ReadPins(operatorsPath(cfg))
	if err != nil {
		return err
	}
	for _, n := range slices.Sorted(maps.Keys(pins)) {
		fmt.Fprintf(w, "%s  %s\n", n, base64.StdEncoding.EncodeToString(pins[n]))
	}
	return nil
}

// operatorsCommand groups the offline operator identity tools.
func operatorsCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "operators", Short: "Mint, list and revoke operator identities (offline)"}
	var o mintOptions
	mint := &cobra.Command{
		Use:   "mint",
		Short: "Build an operatorctl binary with a fresh embedded identity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			o.Src = os.Getenv("RHIZ0ME_OPERATOR_SRC")
			if o.Src == "" {
				return errors.New("RHIZ0ME_OPERATOR_SRC is not set")
			}
			return mintOperator(cmd.Context(), store, cfg, o, defaultOperatorBuilder, cmd.OutOrStdout())
		},
	}
	f := mint.Flags()
	f.StringVar(&o.Name, "name", "", "operator name")
	f.StringVar(&o.Arch, "arch", "", "amd64 or arm64")
	f.StringVar(&o.OutDir, "out", "", "output directory")
	f.StringVar(&o.FactoryAddr, "factory-addr", "https://127.0.0.1:8080", "Factory address to embed")
	f.StringVar(&o.MonitorAddr, "monitor-addr", "https://127.0.0.1:8090", "Monitor address to embed")
	for _, n := range []string{"name", "arch", "out"} {
		_ = mint.MarkFlagRequired(n)
	}
	ls := &cobra.Command{
		Use: "ls", Short: "List operators", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return listOperators(LoadConfig(), cmd.OutOrStdout()) },
	}
	revoke := &cobra.Command{
		Use: "revoke NAME", Short: "Remove an operator", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := LoadConfig()
			store, err := OpenStore(cfg.DBPath)
			if err != nil {
				return err
			}
			defer store.Close()
			return revokeOperator(cmd.Context(), store, cfg, args[0])
		},
	}
	cmd.AddCommand(mint, ls, revoke)
	return cmd
}
