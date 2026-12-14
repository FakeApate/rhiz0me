package builder

import (
	"errors"
	"strings"
	"testing"
)

// lookFrom returns a fake exec.LookPath: a tool in present resolves to /usr/bin/<tool>,
// anything else is reported missing.
func lookFrom(present ...string) func(string) (string, error) {
	set := map[string]bool{}
	for _, p := range present {
		set[p] = true
	}
	return func(bin string) (string, error) {
		if set[bin] {
			return "/usr/bin/" + bin, nil
		}
		return "", errors.New("not found")
	}
}

// TestDoctorOptionalMissingDoesNotFail verifies that a missing OPTIONAL tool (objcopy) is
// reported as an advisory warning but does not fail the check when every required tool is
// present.
func TestDoctorOptionalMissingDoesNotFail(t *testing.T) {
	required := []prerequisite{{"cargo", "h"}, {"rustc", "h"}}
	optional := []prerequisite{{"objcopy", "strips the .comment fingerprint (best-effort)"}}
	var b strings.Builder

	err := runDoctor(&b, required, optional, lookFrom("cargo", "rustc"))
	if err != nil {
		t.Fatalf("optional tool missing must not fail Doctor, got: %v", err)
	}
	out := b.String()
	if !strings.Contains(out, "objcopy") || !strings.Contains(out, "optional") {
		t.Errorf("expected an objcopy advisory line, got:\n%s", out)
	}
	if !strings.Contains(out, "all prerequisites satisfied") {
		t.Errorf("expected success summary, got:\n%s", out)
	}
}

// TestDoctorRequiredMissingFails verifies a missing REQUIRED tool fails with a count.
func TestDoctorRequiredMissingFails(t *testing.T) {
	required := []prerequisite{{"cargo", "h"}, {"zig", "h"}}
	optional := []prerequisite{{"objcopy", "h"}}
	var b strings.Builder

	err := runDoctor(&b, required, optional, lookFrom("cargo", "objcopy"))
	if err == nil {
		t.Fatal("expected an error when a required tool is missing")
	}
	if !strings.Contains(b.String(), "✗ zig") {
		t.Errorf("expected a failure line for zig, got:\n%s", b.String())
	}
}

// TestDoctorOptionalPresentReportsOK verifies a present optional tool is reported with ✓.
func TestDoctorOptionalPresentReportsOK(t *testing.T) {
	var b strings.Builder
	err := runDoctor(&b, []prerequisite{{"cargo", "h"}}, []prerequisite{{"objcopy", "h"}},
		lookFrom("cargo", "objcopy"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(b.String(), "✓ objcopy") {
		t.Errorf("expected objcopy reported present, got:\n%s", b.String())
	}
}
