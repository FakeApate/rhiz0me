// Package enumtok maps contract enum values to the lowercase tokens that manifests, flags,
// stores and output use: ARCH_X86_64 is "x86_64". It reads the names from the generated
// descriptors, so a new enum value needs no change here. operator/internal/enumtok is
// the same file for the operator module.
package enumtok

import (
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

type enum interface {
	~int32
	protoreflect.Enum
}

// Token is v's value name without its type prefix, lowercased. A number the descriptor
// does not know, sent by a newer peer, is "unknown".
func Token(v protoreflect.Enum) string {
	d := v.Descriptor().Values().ByNumber(v.Number())
	if d == nil {
		return "unknown"
	}
	return token(d)
}

func token(d protoreflect.EnumValueDescriptor) string {
	_, t, _ := strings.Cut(string(d.Name()), "_")
	return strings.ToLower(t)
}

// Default is v, or the enum's default when v is unspecified. Every contract enum numbers
// its default 1.
func Default[E enum](v E) E {
	if v == 0 {
		return 1
	}
	return v
}

// Parse returns the value whose token is s. The unspecified value never matches.
func Parse[E enum](s string) (E, bool) {
	var zero E
	values := zero.Descriptor().Values()
	for i := range values.Len() {
		if d := values.Get(i); d.Number() != 0 && token(d) == s {
			return E(d.Number()), true
		}
	}
	return zero, false
}

// Tokens lists the token of every specified value, in declaration order.
func Tokens[E enum]() []string {
	var zero E
	values := zero.Descriptor().Values()
	var out []string
	for i := range values.Len() {
		if d := values.Get(i); d.Number() != 0 {
			out = append(out, token(d))
		}
	}
	return out
}
