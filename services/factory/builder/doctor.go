package builder

// Checking that the host has the toolchain the node build needs.

import (
	"fmt"
	"io"
	"os/exec"
)

// prerequisite is an external tool required to build the node.
type prerequisite struct {
	bin  string // executable looked up on PATH
	hint string // shown when the tool is missing
}

var buildPrerequisites = []prerequisite{
	{"cargo", "install the Rust toolchain via https://rustup.rs"},
	{"rustc", "install the Rust toolchain via https://rustup.rs"},
	// The node is cross-compiled with cargo-zigbuild, which uses zig as the C
	// cross-compiler + linker for every Linux target (see runCargoBuild).
	{"zig", "install zig from https://ziglang.org/download/"},
	{"cargo-zigbuild", "install via `cargo install cargo-zigbuild`"},
}

// optionalTools improve a build but are not required: their absence degrades the result
// rather than failing the mint, so Doctor reports them as advisories.
var optionalTools = []prerequisite{
	// stripCommentSection uses objcopy to remove the .comment build-fingerprint from a
	// prod binary; without it the (valid) binary keeps that section (see stripCommentSection).
	{"objcopy", "install binutils so prod node binaries get their .comment fingerprint stripped (builds still succeed without it)"},
}

// Doctor checks that the node-build prerequisites are on PATH, writing a report
// to out and returning an error if any required tool is missing. Optional tools are
// reported as advisories and never fail the check.
func Doctor(out io.Writer) error {
	return runDoctor(out, buildPrerequisites, optionalTools, exec.LookPath)
}

// runDoctor is the testable core of Doctor: it resolves each tool through look (so tests can
// inject a fake PATH). A missing required tool counts toward the failure; a missing optional
// tool only prints an advisory.
func runDoctor(out io.Writer, required, optional []prerequisite, look func(string) (string, error)) error {
	missing := 0
	for _, p := range required {
		path, err := look(p.bin)
		if err != nil {
			missing++
			fmt.Fprintf(out, "✗ %-6s not found: %s\n", p.bin, p.hint)
			continue
		}
		fmt.Fprintf(out, "✓ %-6s %s\n", p.bin, path)
	}
	for _, p := range optional {
		path, err := look(p.bin)
		if err != nil {
			fmt.Fprintf(out, "⚠ %-6s not found (optional): %s\n", p.bin, p.hint)
			continue
		}
		fmt.Fprintf(out, "✓ %-6s %s\n", p.bin, path)
	}
	if missing > 0 {
		return fmt.Errorf("%d prerequisite(s) missing", missing)
	}
	fmt.Fprintln(out, "all prerequisites satisfied")
	return nil
}
