package builder

// The node build, in-process. Build mints a fresh key pair with credgen, then
// builds the node crate with cargo so the binary embeds those keys, depositing
// node + manifest.json under <OutputDir>/<id>/. Every minted key file except the
// client-auth private line is then deleted: the binary embeds what it needs. The caller
// records the node and then calls Deposit, which moves that private line into the vault.
// It returns a typed Result, including the manifest and its digest.
//
// Builds must run one at a time (the node crate shares one cargo target dir, so
// concurrent builds would race); the caller serializes them.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Build profile names, recorded in the manifest and surfaced through the seam so a
// debug node is clearly marked. ProfileProd is the hardened, silent, stripped
// release; ProfileDebug is the observable build (tracing logs, unstripped).
const (
	ProfileProd  = "prod"
	ProfileDebug = "debug"
)

// profileName maps the debug flag to its recorded profile name.
func profileName(debug bool) string {
	if debug {
		return ProfileDebug
	}
	return ProfileProd
}

// PlatformLinux is the only supported platform; an empty/absent platform is treated as
// PlatformLinux. Recorded in the manifest and surfaced through the seam.
const PlatformLinux = "linux"

// Architecture names, recorded in the manifest and surfaced through the seam. The
// values match what `uname -m` reports on a Linux target. ArchAMD64 is the default;
// an empty/absent arch is treated as ArchAMD64.
const (
	ArchAMD64 = "x86_64"
	ArchARMv6 = "armv6l"
)

// platformArch keys the target table by the (platform, arch) pair.
type platformArch struct{ platform, arch string }

// Target is one supported build target: the Rust triple cargo builds for, and the
// filename the built binary is deposited under. A platform whose executables carry
// an extension records it here rather than in the call sites.
type Target struct {
	Triple string
	Binary string
}

// targets maps each supported (platform, arch) pair to its build target. The Linux
// targets are fully static musl, so the shipped ELF has no glibc version dependency.
var targets = map[platformArch]Target{
	{PlatformLinux, ArchAMD64}: {Triple: "x86_64-unknown-linux-musl", Binary: NodeFileName},
	{PlatformLinux, ArchARMv6}: {Triple: "arm-unknown-linux-musleabihf", Binary: NodeFileName},
}

// ResolveTarget resolves a (platform, arch) pair to its build target. An empty
// platform defaults to PlatformLinux; an empty arch defaults to ArchAMD64. An
// unsupported pair or an unknown axis returns ok=false.
func ResolveTarget(platform, arch string) (Target, bool) {
	if platform == "" {
		platform = PlatformLinux
	}
	if arch == "" {
		arch = ArchAMD64
	}
	t, ok := targets[platformArch{platform, arch}]
	return t, ok
}

// BinaryName is the filename a node built for this (platform, arch) pair is deposited
// under. An unresolved pair falls back to NodeFileName, so a record written by a newer
// factory still resolves to a path the download checks can hash.
func BinaryName(platform, arch string) string {
	if t, ok := ResolveTarget(platform, arch); ok {
		return t.Binary
	}
	return NodeFileName
}

// platformName normalises a platform to its recorded name (empty -> the Linux default).
func platformName(platform string) string {
	if platform == "" {
		return PlatformLinux
	}
	return platform
}

// archName normalises an arch to its recorded name (empty -> the AMD64 default).
func archName(arch string) string {
	if arch == "" {
		return ArchAMD64
	}
	return arch
}

// NormalizeArch validates a caller-supplied arch and returns its canonical name. An
// empty arch normalises to ArchAMD64; an unsupported arch returns ok=false. It does
// NOT validate the (platform, arch) pairing; ResolveTarget rejects an unsupported pair.
func NormalizeArch(arch string) (string, bool) {
	switch arch {
	case "", ArchAMD64:
		return ArchAMD64, true
	case ArchARMv6:
		return ArchARMv6, true
	default:
		return "", false
	}
}

// NormalizePlatform validates a caller-supplied platform and returns its canonical
// name. An empty platform normalises to PlatformLinux; an unsupported platform returns
// ok=false. It does NOT validate the (platform, arch) pairing.
func NormalizePlatform(platform string) (string, bool) {
	switch platform {
	case "", PlatformLinux:
		return PlatformLinux, true
	default:
		return "", false
	}
}

// Options are the inputs to Build.
type Options struct {
	CredgenExe    string // path to the credgen executable
	CargoManifest string // path to the node crate's Cargo.toml
	OutputDir     string // root under which <id>/ is created
	ID            string // node id + subfolder name; a fresh UUID when empty
	// Debug selects the observable "debug" profile (logging, unstripped) instead of
	// the hardened, silent "prod" release. Recorded in the manifest as the profile.
	Debug bool
	// Arch selects the target architecture: ArchAMD64 (default) or ArchARMv6.
	// Empty is treated as ArchAMD64. Recorded in the manifest.
	Arch string
	// Platform selects the target OS: only PlatformLinux is supported, and an empty
	// platform is treated as PlatformLinux. Recorded in the manifest.
	Platform string
}

// Result is what a successful Build produced.
type Result struct {
	ID             string
	Folder         string // <OutputDir>/<id>
	OnionURL       string
	Manifest       Manifest
	ManifestSHA256 string // digest of manifest.json; the registry's trust anchor
}

// Build runs the full mint+compile pipeline, streaming progress to out.
func Build(ctx context.Context, out io.Writer, opts Options) (_ Result, err error) {
	// Resolve to absolute paths up front: the node's build script resolves
	// relative HS_*_PATH values from the crate root, not our cwd, so they must
	// be absolute to point at the keys we just minted.
	credgenExe, err := filepath.Abs(opts.CredgenExe)
	if err != nil {
		return Result{}, err
	}
	cargoManifest, err := filepath.Abs(opts.CargoManifest)
	if err != nil {
		return Result{}, err
	}
	outputDir, err := filepath.Abs(opts.OutputDir)
	if err != nil {
		return Result{}, err
	}

	// Each node gets its own UUID-named subfolder so repeated runs never collide
	// (and credgen never trips over a previous run's key material).
	id := opts.ID
	if id == "" {
		id = uuid.NewString()
	}

	// Resolve the target up front so an unsupported arch fails before any key
	// material is minted.
	target, ok := ResolveTarget(opts.Platform, opts.Arch)
	if !ok {
		return Result{}, fmt.Errorf("unsupported platform/arch %q/%q", opts.Platform, opts.Arch)
	}
	nodeDir := filepath.Join(outputDir, id)
	keysDir := filepath.Join(nodeDir, "keys")
	if err := os.MkdirAll(keysDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("creating keys dir: %w", err)
	}
	// A failed build leaves no minted key material behind: nothing records the folder.
	defer func() {
		if err != nil {
			os.RemoveAll(nodeDir)
		}
	}()

	idKey := filepath.Join(keysDir, "hs_identity.key")
	authPub := filepath.Join(keysDir, "hs_client_auth.pub")
	authPriv := filepath.Join(keysDir, "hs_client_auth.auth_private")

	// 1. Mint the key material (credgen refuses to overwrite, so a pre-existing
	//    key surfaces as a hard error rather than reusing a stale identity).
	onion, err := runCredgen(ctx, out, credgenExe, idKey, keysDir)
	if err != nil {
		return Result{}, err
	}

	// 2. Build the node, pointing its build script at the freshly minted keys
	//    (and the node's id) so they are embedded in the binary.
	bin, err := runCargoBuild(ctx, out, cargoManifest, idKey, authPub, id, target.Triple, opts.Debug)
	if err != nil {
		return Result{}, err
	}

	// 3. Deposit the binary alongside its keys.
	dest := filepath.Join(nodeDir, target.Binary)
	if err := CopyFile(bin, dest, 0o755); err != nil {
		return Result{}, fmt.Errorf("copying node binary: %w", err)
	}

	// 3b. Post-link fingerprint scrub, before the binary is hashed so the manifest
	//     digest covers the scrubbed artifact. Prod drops the `.comment` section (an ELF
	//     compiler-version fingerprint; a debug build keeps it).
	if !opts.Debug {
		stripCommentSection(ctx, out, dest)
	}

	// 4. Record provenance and commit it atomically, hashing the manifest so its
	//    digest is the trust anchor.
	sum, err := SHA256File(dest)
	if err != nil {
		return Result{}, fmt.Errorf("hashing node binary: %w", err)
	}
	m := Manifest{
		SchemaVersion: ManifestSchemaVersion,
		ID:            id,
		Timestamp:     time.Now().UTC().Format(time.RFC3339),
		OnionURL:      onion,
		BinarySHA256:  sum,
		Profile:       profileName(opts.Debug),
		Arch:          archName(opts.Arch),
		Platform:      platformName(opts.Platform),
	}
	manifestPath := filepath.Join(nodeDir, ManifestFileName)
	if err := writeManifest(manifestPath, m); err != nil {
		return Result{}, fmt.Errorf("writing manifest: %w", err)
	}
	manifestSum, err := SHA256File(manifestPath)
	if err != nil {
		return Result{}, fmt.Errorf("hashing manifest: %w", err)
	}

	// 5. Delete the minted key files the binary already embeds. The client-auth private
	//    line stays until Deposit moves it into the vault.
	if err := scrubKeys(keysDir, authPriv); err != nil {
		return Result{}, fmt.Errorf("removing minted keys: %w", err)
	}

	fmt.Fprintln(out)
	fmt.Fprintf(out, "Node ID:           %s\n", id)
	fmt.Fprintf(out, "Built node:        %s\n", dest)
	if onion != "" {
		fmt.Fprintf(out, "Onion address:     %s\n", onion)
	}
	fmt.Fprintf(out, "Manifest:          %s\n", manifestPath)

	return Result{
		ID:             id,
		Folder:         nodeDir,
		OnionURL:       onion,
		Manifest:       m,
		ManifestSHA256: manifestSum,
	}, nil
}

// nodeBuildArgs builds the cargo argument list for a node compile targeting the
// given Rust triple. It uses the `zigbuild` subcommand (cargo-zigbuild) so the
// C deps (ring, bundled sqlite, zstd) cross-compile against musl via `zig cc` for
// any target uniformly. prod is the hardened `--release`; debug builds the
// unstripped `dbg` profile with the `debug-logging` feature so the node logs (see
// node/Cargo.toml).
func nodeBuildArgs(manifest, target string, debug bool) []string {
	args := []string{"zigbuild", "--target", target, "--message-format", "json-render-diagnostics", "--manifest-path", manifest}
	var features []string
	if debug {
		features = append(features, "debug-logging")
	}
	if debug {
		args = append(args, "--profile", "dbg")
	} else {
		args = append(args, "--release")
	}
	if len(features) > 0 {
		args = append(args, "--features", strings.Join(features, ","))
	}
	return args
}

// nodeBuildEnv is the env the node's build script reads to embed its material: the HS
// identity key, the authorized-client pubkey, and the node id.
func nodeBuildEnv(idKey, authPub, nodeID string) []string {
	return []string{
		"HS_KEY_PATH=" + idKey,
		"HS_CLIENT_AUTH_PATH=" + authPub,
		"NODE_ID=" + nodeID,
	}
}

// runCargoBuild builds the node crate with the key paths and node id exported to
// its build script, returning the path to the built executable. The profile selects
// the cargo invocation: prod is the hardened, path-scrubbed, silent release; debug
// adds the `debug-logging` feature, builds the unstripped `dbg` profile, and keeps
// real source paths (no remap) so panic locations point at the actual sources.
func runCargoBuild(ctx context.Context, out io.Writer, manifest, idKey, authPub, nodeID, target string, debug bool) (string, error) {
	cmd := exec.CommandContext(ctx, "cargo", nodeBuildArgs(manifest, target, debug)...)

	cmd.Env = os.Environ()
	// Prod adds the path/identifier scrub plus the ELF build-id suppression; a debug
	// build adds nothing, so RUSTFLAGS stays unset.
	var flags string
	if !debug {
		flags = prodHardeningFlags(ctx, manifest)
	}
	cmd.Env = withRustflags(cmd.Env, flags)
	// cargo-zigbuild supplies a `zig cc` cross C compiler for every target, so the C
	// deps compile without a per-target gcc on PATH.
	cmd.Env = append(cmd.Env, nodeBuildEnv(idKey, authPub, nodeID)...)
	cmd.Stderr = out // compile progress and any errors render here

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("starting cargo: %w", err)
	}

	// Cargo streams one JSON object per line; the node's compiler-artifact
	// message carries the path to the executable we want.
	var bin string
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // artifact lines can be large
	for scanner.Scan() {
		var msg struct {
			Reason     string `json:"reason"`
			Executable string `json:"executable"`
			Target     struct {
				Name string `json:"name"`
			} `json:"target"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue // ignore any non-JSON line
		}
		if msg.Reason == "compiler-artifact" && msg.Executable != "" && msg.Target.Name == "node" {
			bin = msg.Executable
		}
	}
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("running cargo build: %w", err)
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("reading cargo output: %w", err)
	}
	if bin == "" {
		return "", fmt.Errorf("cargo build produced no node executable")
	}
	return bin, nil
}

// pathRemapFlags builds the `--remap-path-prefix` rustc flags that scrub
// build-machine paths out of the node binary, so the shipped artifact carries no
// `/home/<user>` or build-dir paths in its panic strings (`file!()`, which survive
// `strip`) or debug info. It remaps the three prefixes that leak (the repo root,
// the cargo registry, and the toolchain sysroot) to stable placeholders.
// Best-effort: a prefix that can't be resolved is simply omitted.
func pathRemapFlags(ctx context.Context, manifest string) string {
	var flags []string
	// Repo root: the manifest is <repo>/node/Cargo.toml, so two dirs up covers the
	// node crate root and its path dependency node/keyfmt.
	if root := filepath.Dir(filepath.Dir(manifest)); root != "" && root != "." {
		flags = append(flags, "--remap-path-prefix="+root+"=/build")
	}
	// Cargo registry: $CARGO_HOME (or ~/.cargo) holds the dependency sources whose
	// panic file!() strings would otherwise leak.
	cargoHome := os.Getenv("CARGO_HOME")
	if cargoHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			cargoHome = filepath.Join(home, ".cargo")
		}
	}
	if cargoHome != "" {
		flags = append(flags, "--remap-path-prefix="+cargoHome+"=/cargo")
	}
	// Toolchain sysroot: std's own panic strings point at the local rust-src.
	if outp, err := exec.CommandContext(ctx, "rustc", "--print", "sysroot").Output(); err == nil {
		if sysroot := strings.TrimSpace(string(outp)); sysroot != "" {
			flags = append(flags, "--remap-path-prefix="+sysroot+"=/rust")
		}
	}
	return strings.Join(flags, " ")
}

// buildIDFlag tells the GNU linker not to emit a build-id note (an ELF per-build
// fingerprint the running node has no use for). Single token, no embedded space.
const buildIDFlag = "-Clink-arg=-Wl,--build-id=none"

// prodHardeningFlags are the extra rustc flags for the shipped prod binary: the
// path-remap scrub (pathRemapFlags) plus the ELF build-id suppression.
func prodHardeningFlags(ctx context.Context, manifest string) string {
	remap := pathRemapFlags(ctx, manifest)
	if remap == "" {
		return buildIDFlag
	}
	return remap + " " + buildIDFlag
}

// stripCommentSection removes the `.comment` ELF section from a built binary. That
// section carries compiler version strings ("rustc version ...", "GCC: ..."): a
// build fingerprint that is not loaded at runtime, so removing it is safe. Best-effort:
// objcopy ships with the binutils the toolchain links through, but if it is missing or
// errors we log and keep the (valid) binary rather than failing the mint.
func stripCommentSection(ctx context.Context, out io.Writer, bin string) {
	cmd := exec.CommandContext(ctx, "objcopy", "--remove-section", ".comment", bin)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(out, "warning: could not strip .comment from %s: %v\n", filepath.Base(bin), err)
	}
}

// withRustflags returns env with `add` merged into its RUSTFLAGS entry (ours first,
// any pre-existing value appended), collapsing to a single RUSTFLAGS so a stray
// duplicate can't shadow it. An empty `add` returns env unchanged.
func withRustflags(env []string, add string) []string {
	if add == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	existing := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "RUSTFLAGS="); ok {
			existing = v
			continue
		}
		out = append(out, kv)
	}
	if existing != "" {
		add += " " + existing
	}
	return append(out, "RUSTFLAGS="+add)
}

// CopyFile copies src to dst, creating or truncating dst with the given mode.
func CopyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil { // enforce mode even if dst pre-existed
		out.Close()
		return err
	}
	return out.Close()
}

// scrubKeys deletes every key file credgen minted into keysDir except authPriv: the
// binary embeds the identity and the client-auth public line, so only the private line,
// the access credential, is still needed.
func scrubKeys(keysDir, authPriv string) error {
	entries, err := os.ReadDir(keysDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if p := filepath.Join(keysDir, e.Name()); p != authPriv {
			if err := os.Remove(p); err != nil {
				return err
			}
		}
	}
	return nil
}
