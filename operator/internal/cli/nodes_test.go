package cli

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	"github.com/fakeapate/rhiz0me/operator/internal/factorytest"
)

// run executes operatorctl with args, capturing combined output. Fails the test if
// the command errors.
func run(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec(args...)
	if err != nil {
		t.Fatalf("operatorctl %v: %v\n%s", args, err, out)
	}
	return out
}

// runErr executes operatorctl expecting an error, returning combined output + err.
func runErr(t *testing.T, args ...string) (string, error) {
	t.Helper()
	return exec(args...)
}

func exec(args ...string) (string, error) {
	root := NewRootCommand()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func TestNodesLs(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		ListFn: func(*factoryv1.ListNodesRequest) (*factoryv1.ListNodesResponse, error) {
			return &factoryv1.ListNodesResponse{Nodes: []*factoryv1.ProvisioningRecord{
				{Id: "n1", Lifecycle: factoryv1.Lifecycle_LIFECYCLE_ACTIVE, OnionUrl: "abc.onion", MintedAt: "2026-06-01T12:00:00Z"},
			}}, nil
		},
	})
	out := run(t, "nodes", "ls", "--addr", addr)
	if !strings.Contains(out, "n1") || !strings.Contains(out, "active") {
		t.Fatalf("missing node row: %q", out)
	}
}

func TestNodesInspectNotFound(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		GetFn: func(*factoryv1.GetNodeRequest) (*factoryv1.GetNodeResponse, error) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("nope"))
		},
	})
	out, err := runErr(t, "nodes", "inspect", "ghost", "--addr", addr)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(out+err.Error(), "ghost") || !strings.Contains(out+err.Error(), "not found") {
		t.Fatalf("want not-found message, got out=%q err=%v", out, err)
	}
}

func TestNodesInspectJSON(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		GetFn: func(*factoryv1.GetNodeRequest) (*factoryv1.GetNodeResponse, error) {
			return &factoryv1.GetNodeResponse{Node: &factoryv1.ProvisioningRecord{Id: "n1", OnionUrl: "abc.onion"}}, nil
		},
	})
	out := run(t, "nodes", "inspect", "n1", "--json", "--addr", addr)
	if !strings.Contains(out, `"onionUrl"`) && !strings.Contains(out, `"onion_url"`) {
		t.Fatalf("json output missing onion field: %q", out)
	}
}

func TestNodesMintStreamsAndSucceeds(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			return &factoryv1.MintNodeResponse{JobId: "j1", NodeId: "n1"}, nil
		},
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "running"})
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_LOG, Line: "compiling"})
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "succeeded"})
			return nil
		},
	})
	out := run(t, "nodes", "mint", "--profile", "debug", "--addr", addr)
	for _, want := range []string{"n1", "compiling", "succeeded"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q: %q", want, out)
		}
	}
}

func TestNodesMintFailsNonZero(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			return &factoryv1.MintNodeResponse{JobId: "j1", NodeId: "n1"}, nil
		},
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "failed", Error: "boom"})
			return nil
		},
	})
	_, err := runErr(t, "nodes", "mint", "--addr", addr)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("want failure with reason, got %v", err)
	}
}

// TestNodesMintSurfacesStreamError verifies that a watch stream that ends with a
// transport error (not a clean "failed" state event) surfaces the real reason rather
// than the generic "stream ended before completion" message.
func TestNodesMintSurfacesStreamError(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		MintFn: func(*factoryv1.MintNodeRequest) (*factoryv1.MintNodeResponse, error) {
			return &factoryv1.MintNodeResponse{JobId: "j1", NodeId: "n1"}, nil
		},
		WatchFn: func(_ *factoryv1.WatchJobRequest, s *connect.ServerStream[factoryv1.JobEvent]) error {
			_ = s.Send(&factoryv1.JobEvent{Type: factoryv1.JobEventType_JOB_EVENT_TYPE_STATE, State: "running"})
			return connect.NewError(connect.CodeInternal, errors.New("registry exploded"))
		},
	})
	_, err := runErr(t, "nodes", "mint", "--addr", addr)
	if err == nil || !strings.Contains(err.Error(), "registry exploded") {
		t.Fatalf("want stream error surfaced, got %v", err)
	}
}

func TestNodesMintRejectsBadProfile(t *testing.T) {
	_, err := runErr(t, "nodes", "mint", "--profile", "bogus", "--addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "profile") {
		t.Fatalf("want profile validation error, got %v", err)
	}
}

func TestNodesMintRejectsBadArch(t *testing.T) {
	_, err := runErr(t, "nodes", "mint", "--arch", "bogus", "--addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "arch") {
		t.Fatalf("want arch validation error, got %v", err)
	}
}

func TestNodesRm(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		DeleteFn: func(*factoryv1.DeleteNodeRequest) (*factoryv1.DeleteNodeResponse, error) {
			return &factoryv1.DeleteNodeResponse{}, nil
		},
	})
	out := run(t, "nodes", "rm", "n1", "--addr", addr)
	if !strings.Contains(out, "revoked") {
		t.Fatalf("want revoked confirmation, got %q", out)
	}
}

func TestNodesDownloadToFile(t *testing.T) {
	addr := factorytest.Start(t, &factorytest.Fake{
		DownloadFn: func(_ *factoryv1.DownloadArtifactRequest, s *connect.ServerStream[factoryv1.ArtifactChunk]) error {
			_ = s.Send(&factoryv1.ArtifactChunk{Data: []byte("ELF-bytes")})
			return nil
		},
	})
	path := t.TempDir() + "/node.bin"
	run(t, "nodes", "download", "n1", "--binary", "-o", path, "--addr", addr)
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "ELF-bytes" {
		t.Fatalf("file = %q err=%v", got, err)
	}
}

func TestNodesDownloadRequiresExactlyOneKind(t *testing.T) {
	_, err := runErr(t, "nodes", "download", "n1", "--addr", "https://127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("want kind validation error, got %v", err)
	}
}

func TestParsePlatform(t *testing.T) {
	cases := []struct {
		in      string
		want    factoryv1.Platform
		wantErr bool
	}{
		{"linux", factoryv1.Platform_PLATFORM_LINUX, false},
		{"windows", 0, true},
		{"plan9", 0, true},
	}
	for _, tc := range cases {
		got, err := parseFlag[factoryv1.Platform]("os", tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseFlag(os, %q): want error", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parseFlag(os, %q) = %v,%v; want %v", tc.in, got, err, tc.want)
		}
	}
}
