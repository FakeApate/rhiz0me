package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
	"github.com/fakeapate/rhiz0me/operator/internal/mtlstest"
)

func shaHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func serve(t *testing.T, bin, manifest []byte) *Client {
	t.Helper()
	addr := factorytest.Start(t, &factorytest.Fake{
		DownloadFn: func(r *factoryv1.DownloadArtifactRequest, s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			if r.GetKind() == factoryv1.ArtifactKind_ARTIFACT_KIND_MANIFEST {
				return s.Send(&factoryv1.ArtifactChunk{Data: manifest})
			}
			return s.Send(&factoryv1.ArtifactChunk{Data: bin})
		},
	})
	return New(addr, mtlstest.ID)
}

func manifestFor(bin []byte) []byte { return []byte(`{"binary_sha256":"` + shaHex(bin) + `"}`) }

func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func TestDownloadVerifiedWritesBoth(t *testing.T) {
	bin := []byte("binary bytes")
	man := manifestFor(bin)
	dir := filepath.Join(t.TempDir(), "out")
	bp, mp, err := serve(t, bin, man).DownloadVerified(context.Background(), "id", shaHex(man), dir)
	if err != nil {
		t.Fatal(err)
	}
	if bp != filepath.Join(dir, "node") || mp != filepath.Join(dir, "manifest.json") {
		t.Fatalf("paths %q %q", bp, mp)
	}
	if got, _ := os.ReadFile(bp); string(got) != string(bin) {
		t.Fatalf("bin %q", got)
	}
	if got, _ := os.ReadFile(mp); string(got) != string(man) {
		t.Fatalf("manifest %q", got)
	}
	if fi, _ := os.Stat(bp); fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if n := names(t, dir); len(n) != 2 {
		t.Fatalf("files %v", n)
	}
}

func TestDownloadVerifiedManifestMismatch(t *testing.T) {
	bin := []byte("b")
	dir := t.TempDir()
	_, _, err := serve(t, bin, manifestFor(bin)).DownloadVerified(context.Background(), "id", shaHex([]byte("other")), dir)
	if !errors.Is(err, ErrManifestMismatch) {
		t.Fatalf("err = %v", err)
	}
	if n := names(t, dir); len(n) != 0 {
		t.Fatalf("files %v", n)
	}
}

func TestDownloadVerifiedBinaryMismatch(t *testing.T) {
	man := manifestFor([]byte("another binary"))
	dir := t.TempDir()
	_, _, err := serve(t, []byte("b"), man).DownloadVerified(context.Background(), "id", shaHex(man), dir)
	if !errors.Is(err, ErrBinaryMismatch) {
		t.Fatalf("err = %v", err)
	}
	if n := names(t, dir); len(n) != 0 {
		t.Fatalf("files %v", n)
	}
}

func TestDownloadVerifiedStreamError(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		DownloadFn: func(*factoryv1.DownloadArtifactRequest, *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("node revoked"))
		},
	})
	dir := t.TempDir()
	if _, _, err := New(addr, mtlstest.ID).DownloadVerified(context.Background(), "id", "x", dir); err == nil {
		t.Fatal("want error")
	}
	if n := names(t, dir); len(n) != 0 {
		t.Fatalf("files %v", n)
	}
}

func TestDownloadVerifiedRefusesExisting(t *testing.T) {
	bin := []byte("b")
	man := manifestFor(bin)
	dir := t.TempDir()
	existing := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(existing, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := serve(t, bin, man).DownloadVerified(context.Background(), "id", shaHex(man), dir)
	if !errors.Is(err, ErrTargetExists) || !strings.Contains(err.Error(), existing) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(existing); string(got) != "keep" {
		t.Fatalf("overwritten: %q", got)
	}
	if n := names(t, dir); len(n) != 1 {
		t.Fatalf("files %v", n)
	}
}
