package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fakeapate/rhiz0me/services/factory/builder"
	"github.com/fakeapate/rhiz0me/services/factory/registry/internal/model"
)

// writeManifestFile writes m as manifest.json under dir (creating dir). It marshals
// the exported builder.Manifest directly, so it needs none of the builder's
// unexported writer.
func writeManifestFile(t *testing.T, dir string, m builder.Manifest) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, builder.ManifestFileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListNodesShowsManifestFields(t *testing.T) {
	s := openMemStore(t)
	dir := t.TempDir()
	pathA := filepath.Join(dir, "a")
	writeManifestFile(t, pathA, builder.Manifest{
		SchemaVersion: builder.ManifestSchemaVersion, ID: "a",
		OnionURL: "abc.onion", Profile: "prod", Arch: "x86_64",
		Timestamp: "2026-06-10T00:00:00Z", BinarySHA256: "deadbeef",
	})
	if err := s.Create(context.Background(), Node{ID: "a", ManifestSHA256: "sha-a"}); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := listNodes(context.Background(), s, dir, &buf); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a", "active", "prod", "x86_64", "abc.onion"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("ls output missing %q:\n%s", want, buf.String())
		}
	}
}

func TestListNodesMissingManifestStillListed(t *testing.T) {
	s := openMemStore(t)
	dataRoot := t.TempDir()
	if err := s.Create(context.Background(), Node{ID: "b", ManifestSHA256: "sha-b"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := listNodes(context.Background(), s, dataRoot, &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "b") {
		t.Errorf("node with unreadable manifest should still be listed:\n%s", buf.String())
	}
}

func TestInspectNodeShowsDetail(t *testing.T) {
	s := openMemStore(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "n1")
	writeManifestFile(t, path, builder.Manifest{
		SchemaVersion: builder.ManifestSchemaVersion, ID: "n1",
		OnionURL: "xyz.onion", Profile: "debug", Arch: "armv6l",
		Timestamp: "2026-06-10T12:00:00Z", BinarySHA256: "cafef00d",
	})
	if err := s.Create(context.Background(), Node{ID: "n1", ManifestSHA256: "sha-n1"}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := inspectNode(context.Background(), s, "n1", dir, &buf); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"n1", "xyz.onion", "debug", "armv6l", "cafef00d", "sha-n1"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("inspect missing %q:\n%s", want, buf.String())
		}
	}
}

func TestInspectNodeNotFound(t *testing.T) {
	s := openMemStore(t)
	if err := inspectNode(context.Background(), s, "ghost", "", io.Discard); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inspect ghost = %v, want ErrNotFound", err)
	}
}

func TestRevokeNodeMarksVaultAndFlipsLifecycle(t *testing.T) {
	s := openMemStore(t)
	vault := t.TempDir()
	if err := s.Create(context.Background(), Node{ID: "r1", ManifestSHA256: "sha"}); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(vault, "r1"+builder.CredSuffix)
	if err := os.WriteFile(cred, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := revokeNode(context.Background(), s, vault, "r1", io.Discard); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(vault, "r1"+builder.RevokedSuffix)); err != nil {
		t.Errorf("revocation marker missing: %v", err)
	}
	if got, err := os.ReadFile(cred); err != nil || string(got) != "secret" {
		t.Errorf("credential changed by revoke: %q, %v", got, err)
	}
	n, err := s.Get(context.Background(), "r1")
	if err != nil {
		t.Fatalf("revoked node should still exist: %v", err)
	}
	if n.Lifecycle != model.LifecycleRevoked {
		t.Errorf("lifecycle = %q, want revoked", n.Lifecycle)
	}
}

func TestRevokeNodeUnknown(t *testing.T) {
	s := openMemStore(t)
	if err := revokeNode(context.Background(), s, "", "ghost", io.Discard); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoke ghost = %v, want ErrNotFound", err)
	}
}

func TestDownloadNodeCopiesBothByDefault(t *testing.T) {
	s := openMemStore(t)
	dataRoot := t.TempDir()
	srcDir := filepath.Join(dataRoot, "d1")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, builder.NodeFileName), []byte("ELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	sealNode(t, s, dataRoot, "d1")

	dest := t.TempDir()
	if err := downloadNode(context.Background(), s, "d1", false, false, dataRoot, dest, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{builder.NodeFileName, builder.ManifestFileName} {
		if _, err := os.Stat(filepath.Join(dest, name)); err != nil {
			t.Errorf("expected %s copied: %v", name, err)
		}
	}
}

func TestDownloadNodeManifestOnly(t *testing.T) {
	s := openMemStore(t)
	dataRoot := t.TempDir()
	srcDir := filepath.Join(dataRoot, "d2")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, builder.NodeFileName), []byte("ELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	sealNode(t, s, dataRoot, "d2")

	dest := t.TempDir()
	if err := downloadNode(context.Background(), s, "d2", false, true, dataRoot, dest, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, builder.ManifestFileName)); err != nil {
		t.Errorf("manifest not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, builder.NodeFileName)); !os.IsNotExist(err) {
		t.Errorf("binary should not be copied with --manifest")
	}
}

func TestDownloadNodeBinaryOnly(t *testing.T) {
	s := openMemStore(t)
	dataRoot := t.TempDir()
	srcDir := filepath.Join(dataRoot, "d3")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, builder.NodeFileName), []byte("ELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	sealNode(t, s, dataRoot, "d3")

	dest := t.TempDir()
	if err := downloadNode(context.Background(), s, "d3", true, false, dataRoot, dest, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, builder.NodeFileName)); err != nil {
		t.Errorf("binary not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, builder.ManifestFileName)); !os.IsNotExist(err) {
		t.Errorf("manifest should not be copied with --binary")
	}
}

func TestBuildNodeRequiresCredgen(t *testing.T) {
	cfg := Config{Credgen: "", Cargo: "/some/Cargo.toml", DataRoot: t.TempDir(), DBPath: ":memory:"}
	err := buildNode(context.Background(), cfg, buildParams{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "RHIZ0ME_CREDGEN") {
		t.Fatalf("want a credgen error mentioning RHIZ0ME_CREDGEN, got %v", err)
	}
}

func TestBuildNodeRequiresCargo(t *testing.T) {
	cfg := Config{Credgen: "/some/credgen", Cargo: "", DataRoot: t.TempDir(), DBPath: ":memory:"}
	err := buildNode(context.Background(), cfg, buildParams{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "RHIZ0ME_CARGO") {
		t.Fatalf("want a cargo error mentioning RHIZ0ME_CARGO, got %v", err)
	}
}

func TestResolveBuildParams(t *testing.T) {
	cases := []struct {
		profile, arch, os      string
		wantDebug              bool
		wantArch, wantPlatform string
		wantErr                bool
	}{
		{"prod", "x86_64", "linux", false, "x86_64", "linux", false},
		{"debug", "armv6l", "", true, "armv6l", "linux", false}, // empty os -> linux
		{"prod", "x86_64", "windows", false, "", "", true},      // windows is unsupported
		{"bogus", "x86_64", "linux", false, "", "", true},       // bad profile
		{"prod", "sparc", "linux", false, "", "", true},         // bad arch
		{"prod", "x86_64", "plan9", false, "", "", true},        // bad os
	}
	for _, tc := range cases {
		debug, arch, platform, err := resolveBuildParams(tc.profile, tc.arch, tc.os)
		if tc.wantErr {
			if err == nil {
				t.Errorf("profile=%q arch=%q os=%q: want error", tc.profile, tc.arch, tc.os)
			}
			continue
		}
		if err != nil {
			t.Errorf("profile=%q arch=%q os=%q: %v", tc.profile, tc.arch, tc.os, err)
			continue
		}
		if debug != tc.wantDebug || arch != tc.wantArch || platform != tc.wantPlatform {
			t.Errorf("profile=%q arch=%q os=%q: got (debug=%v arch=%q platform=%q), want (%v %q %q)",
				tc.profile, tc.arch, tc.os, debug, arch, platform, tc.wantDebug, tc.wantArch, tc.wantPlatform)
		}
	}
}

// sealNode writes a binary and a manifest that certifies it into dataRoot/id and
// records the manifest digest in the store, as a real mint does.
func sealNode(t *testing.T, s Store, dataRoot, id string) {
	t.Helper()
	dir := filepath.Join(dataRoot, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, builder.NodeFileName)
	if err := os.WriteFile(bin, []byte("ELF"), 0o755); err != nil {
		t.Fatal(err)
	}
	binSum, err := builder.SHA256File(bin)
	if err != nil {
		t.Fatal(err)
	}
	writeManifestFile(t, dir, builder.Manifest{SchemaVersion: builder.ManifestSchemaVersion, ID: id, BinarySHA256: binSum})
	sum, err := builder.SHA256File(filepath.Join(dir, builder.ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Create(context.Background(), Node{ID: id, ManifestSHA256: sum}); err != nil {
		t.Fatal(err)
	}
}

func assertDestEmpty(t *testing.T, dest string) {
	t.Helper()
	if ents, _ := os.ReadDir(dest); len(ents) != 0 {
		t.Fatalf("refusal left files in destination: %v", ents)
	}
}

func TestDownloadNodeRefusesRevoked(t *testing.T) {
	s := openMemStore(t)
	dataRoot, dest := t.TempDir(), t.TempDir()
	sealNode(t, s, dataRoot, "r1")
	if err := s.Revoke(context.Background(), "r1"); err != nil {
		t.Fatal(err)
	}
	err := downloadNode(context.Background(), s, "r1", false, false, dataRoot, dest, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "node revoked") {
		t.Fatalf("err = %v, want node revoked", err)
	}
	assertDestEmpty(t, dest)
}

func TestDownloadNodeRefusesTamperedManifest(t *testing.T) {
	s := openMemStore(t)
	dataRoot, dest := t.TempDir(), t.TempDir()
	sealNode(t, s, dataRoot, "t1")
	if err := os.WriteFile(filepath.Join(dataRoot, "t1", builder.ManifestFileName), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]bool{{false, false}, {false, true}, {true, false}} {
		err := downloadNode(context.Background(), s, "t1", c[0], c[1], dataRoot, dest, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "manifest digest mismatch") {
			t.Fatalf("flags %v: err = %v, want manifest digest mismatch", c, err)
		}
		assertDestEmpty(t, dest)
	}
}

func TestDownloadNodeRefusesTamperedBinary(t *testing.T) {
	s := openMemStore(t)
	dataRoot, dest := t.TempDir(), t.TempDir()
	sealNode(t, s, dataRoot, "b1")
	if err := os.WriteFile(filepath.Join(dataRoot, "b1", builder.NodeFileName), []byte("evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, binaryOnly := range []bool{false, true} {
		err := downloadNode(context.Background(), s, "b1", binaryOnly, false, dataRoot, dest, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "binary digest mismatch") {
			t.Fatalf("binaryOnly=%v: err = %v, want binary digest mismatch", binaryOnly, err)
		}
		assertDestEmpty(t, dest)
	}
}
