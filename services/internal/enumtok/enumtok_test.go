package enumtok

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	factoryv1 "github.com/fakeapate/rhiz0me/gen/factory/v1"
	monitorv1 "github.com/fakeapate/rhiz0me/gen/monitor/v1"
)

func TestToken(t *testing.T) {
	for _, tc := range []struct {
		v    protoreflect.Enum
		want string
	}{
		{factoryv1.Arch_ARCH_X86_64, "x86_64"},
		{factoryv1.Arch_ARCH_ARMV6L, "armv6l"},
		{factoryv1.Platform_PLATFORM_LINUX, "linux"},
		{factoryv1.Profile_PROFILE_DEBUG, "debug"},
		{factoryv1.Lifecycle_LIFECYCLE_UNSPECIFIED, "unspecified"},
		{monitorv1.Reachability_REACHABILITY_UNREACHABLE, "unreachable"},
		{factoryv1.Arch(99), "unknown"},
	} {
		if got := Token(tc.v); got != tc.want {
			t.Errorf("Token(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}
}

func TestDefault(t *testing.T) {
	if got := Default(factoryv1.Arch_ARCH_UNSPECIFIED); got != factoryv1.Arch_ARCH_X86_64 {
		t.Errorf("Default(unspecified arch) = %v", got)
	}
	if got := Default(factoryv1.Arch_ARCH_ARMV6L); got != factoryv1.Arch_ARCH_ARMV6L {
		t.Errorf("Default(armv6l) = %v", got)
	}
	if got := Default(monitorv1.Reachability_REACHABILITY_UNSPECIFIED); got != monitorv1.Reachability_REACHABILITY_UNKNOWN {
		t.Errorf("Default(unspecified reachability) = %v", got)
	}
}

func TestParse(t *testing.T) {
	if v, ok := Parse[factoryv1.Arch]("armv6l"); !ok || v != factoryv1.Arch_ARCH_ARMV6L {
		t.Errorf("Parse(armv6l) = %v, %v", v, ok)
	}
	if v, ok := Parse[factoryv1.Lifecycle]("revoked"); !ok || v != factoryv1.Lifecycle_LIFECYCLE_REVOKED {
		t.Errorf("Parse(revoked) = %v, %v", v, ok)
	}
	for _, s := range []string{"", "unspecified", "windows", "LINUX"} {
		if v, ok := Parse[factoryv1.Platform](s); ok || v != 0 {
			t.Errorf("Parse(%q) = %v, %v; want unspecified, false", s, v, ok)
		}
	}
}

func TestTokens(t *testing.T) {
	if got := Tokens[factoryv1.Arch](); !slices.Equal(got, []string{"x86_64", "armv6l"}) {
		t.Errorf("Tokens[Arch] = %v", got)
	}
}
