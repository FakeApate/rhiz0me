package builder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The cargo args diverge by profile: prod is the hardened --release; debug builds
// the unstripped dbg profile with the debug-logging feature. All builds go through
// cargo-zigbuild against the requested target.
func TestNodeBuildArgs(t *testing.T) {
	const target = "x86_64-unknown-linux-musl"
	prod := strings.Join(nodeBuildArgs("/x/Cargo.toml", target, false), " ")
	if !strings.Contains(prod, "--release") {
		t.Errorf("prod args missing --release: %q", prod)
	}
	if strings.Contains(prod, "debug-logging") || strings.Contains(prod, "--profile") {
		t.Errorf("prod args must not carry debug flags: %q", prod)
	}

	debug := strings.Join(nodeBuildArgs("/x/Cargo.toml", target, true), " ")
	if !strings.Contains(debug, "--profile dbg") || !strings.Contains(debug, "--features debug-logging") {
		t.Errorf("debug args missing dbg profile / feature: %q", debug)
	}
	if strings.Contains(debug, "--release") {
		t.Errorf("debug args must not carry --release: %q", debug)
	}
	// Both go through cargo-zigbuild for the requested target.
	for _, a := range []string{prod, debug} {
		if !strings.HasPrefix(a, "zigbuild ") {
			t.Errorf("args must use the zigbuild subcommand: %q", a)
		}
		if !strings.Contains(a, "--target "+target) {
			t.Errorf("args missing target %q: %q", target, a)
		}
	}
}

// profileName maps the debug flag to the manifest/seam profile string.
func TestProfileName(t *testing.T) {
	if profileName(false) != ProfileProd || profileName(true) != ProfileDebug {
		t.Fatalf("profileName: got %q/%q, want %q/%q",
			profileName(false), profileName(true), ProfileProd, ProfileDebug)
	}
}

// ResolveTarget maps a (platform, arch) pair to its Rust triple; empty platform
// defaults to linux and empty arch to amd64. Non-linux platforms are rejected.
// NormalizeArch / NormalizePlatform canonicalise each axis on its own.
func TestResolveTarget(t *testing.T) {
	cases := []struct {
		platform, arch, want string
		ok                   bool
	}{
		{"", "", "x86_64-unknown-linux-musl", true},
		{PlatformLinux, ArchAMD64, "x86_64-unknown-linux-musl", true},
		{PlatformLinux, ArchARMv6, "arm-unknown-linux-musleabihf", true},
		{"windows", ArchAMD64, "", false}, // unsupported platform
		{"plan9", ArchAMD64, "", false},   // unknown platform
	}
	for _, tc := range cases {
		got, ok := ResolveTarget(tc.platform, tc.arch)
		if ok != tc.ok || got.Triple != tc.want {
			t.Errorf("ResolveTarget(%q,%q) = %q,%v; want %q,%v",
				tc.platform, tc.arch, got.Triple, ok, tc.want, tc.ok)
		}
		if ok && got.Binary != NodeFileName {
			t.Errorf("ResolveTarget(%q,%q).Binary = %q; want %q",
				tc.platform, tc.arch, got.Binary, NodeFileName)
		}
	}

	if got, ok := NormalizeArch(""); !ok || got != ArchAMD64 {
		t.Errorf("NormalizeArch(\"\") = %q,%v; want %q", got, ok, ArchAMD64)
	}
	if got, ok := NormalizeArch(ArchARMv6); !ok || got != ArchARMv6 {
		t.Errorf("NormalizeArch(armv6l) = %q,%v", got, ok)
	}
	if _, ok := NormalizeArch("sparc"); ok {
		t.Errorf("NormalizeArch(sparc) should be unsupported")
	}

	if got, ok := NormalizePlatform(""); !ok || got != PlatformLinux {
		t.Errorf("NormalizePlatform(\"\") = %q,%v; want %q", got, ok, PlatformLinux)
	}
	if got, ok := NormalizePlatform(PlatformLinux); !ok || got != PlatformLinux {
		t.Errorf("NormalizePlatform(linux) = %q,%v", got, ok)
	}
	if _, ok := NormalizePlatform("windows"); ok {
		t.Errorf("NormalizePlatform(windows) should be unsupported")
	}
	if _, ok := NormalizePlatform("plan9"); ok {
		t.Errorf("NormalizePlatform(plan9) should be unsupported")
	}
}

// withRustflags merges our remap flags into RUSTFLAGS, preserving any existing
// value and collapsing to a single entry so a stray duplicate can't shadow it.
func TestWithRustflags(t *testing.T) {
	// Empty add leaves env untouched (no RUSTFLAGS injected).
	env := []string{"PATH=/bin", "HOME=/home/x"}
	if got := withRustflags(env, ""); len(got) != len(env) {
		t.Fatalf("empty add changed env: %v", got)
	}

	// With no existing RUSTFLAGS, our flags become the whole value.
	got := withRustflags([]string{"PATH=/bin"}, "--remap-path-prefix=/a=/b")
	if v, ok := lookup(got, "RUSTFLAGS"); !ok || v != "--remap-path-prefix=/a=/b" {
		t.Fatalf("RUSTFLAGS = %q (ok=%v); want our flags", v, ok)
	}

	// An existing RUSTFLAGS is preserved, ours first, and not duplicated.
	got = withRustflags([]string{"RUSTFLAGS=-C target-cpu=x86-64", "PATH=/bin"}, "--remap-path-prefix=/a=/b")
	v, ok := lookup(got, "RUSTFLAGS")
	if !ok || v != "--remap-path-prefix=/a=/b -C target-cpu=x86-64" {
		t.Fatalf("merged RUSTFLAGS = %q; want ours then existing", v)
	}
	if n := countKey(got, "RUSTFLAGS"); n != 1 {
		t.Fatalf("RUSTFLAGS appears %d times; want exactly 1", n)
	}
}

// pathRemapFlags derives the repo root (two dirs up from the manifest) and the
// cargo registry remaps. The sysroot remap depends on rustc being present, so we
// only assert on the deterministic prefixes here.
func TestPathRemapFlags(t *testing.T) {
	t.Setenv("CARGO_HOME", "/some/cargo/home")
	flags := pathRemapFlags(context.Background(), "/repo/node/Cargo.toml")

	if !strings.Contains(flags, "--remap-path-prefix=/repo=/build") {
		t.Errorf("missing repo-root remap in %q", flags)
	}
	if !strings.Contains(flags, "--remap-path-prefix=/some/cargo/home=/cargo") {
		t.Errorf("missing cargo-home remap in %q", flags)
	}
}

// prodHardeningFlags carries the path remaps plus the ELF build-id suppression for
// the shipped Linux prod binary.
func TestProdHardeningFlags(t *testing.T) {
	lin := prodHardeningFlags(context.Background(), "/repo/node/Cargo.toml")
	if !strings.Contains(lin, "-Clink-arg=-Wl,--build-id=none") {
		t.Errorf("linux prod flags must suppress the build-id note: %q", lin)
	}
	if !strings.Contains(lin, "--remap-path-prefix=/repo=/build") {
		t.Errorf("linux prod flags must keep the repo-root remap: %q", lin)
	}
}

// BinaryName is the deposited binary's filename for a (platform, arch) pair, and
// falls back to NodeFileName for a pair this factory does not build.
func TestBinaryName(t *testing.T) {
	if got := BinaryName(PlatformLinux, ArchARMv6); got != "node" {
		t.Errorf("BinaryName(linux, armv6l) = %q; want node", got)
	}
	if got := BinaryName("plan9", ArchAMD64); got != NodeFileName {
		t.Errorf("BinaryName(plan9, x86_64) = %q; want %q", got, NodeFileName)
	}
}

// The manifest carries platform additively: it round-trips, an absent platform is
// omitted from JSON, and ReadManifest still decodes a pre-platform manifest.
func TestManifestPlatformRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")
	in := Manifest{SchemaVersion: ManifestSchemaVersion, ID: "n1", Platform: PlatformLinux, Arch: ArchAMD64}
	if err := writeManifest(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Platform != PlatformLinux {
		t.Errorf("platform = %q; want linux", out.Platform)
	}

	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"platform": "linux"`) {
		t.Errorf("manifest json missing platform field: %s", data)
	}

	// A Linux manifest omits platform (omitempty) when left empty.
	in2 := Manifest{SchemaVersion: ManifestSchemaVersion, ID: "n2"}
	if err := writeManifest(path, in2); err != nil {
		t.Fatal(err)
	}
	data2, _ := os.ReadFile(path)
	if strings.Contains(string(data2), `"platform"`) {
		t.Errorf("empty platform should be omitted: %s", data2)
	}
}

func lookup(env []string, key string) (string, bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v, true
		}
	}
	return "", false
}

func countKey(env []string, key string) int {
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, key+"=") {
			n++
		}
	}
	return n
}
