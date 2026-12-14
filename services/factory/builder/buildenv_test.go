package builder

import (
	"slices"
	"testing"
)

func TestNodeBuildEnv(t *testing.T) {
	env := nodeBuildEnv("/k/id.key", "/k/auth.pub", "node-1")
	for _, want := range []string{
		"HS_KEY_PATH=/k/id.key",
		"HS_CLIENT_AUTH_PATH=/k/auth.pub",
		"NODE_ID=node-1",
	} {
		if !slices.Contains(env, want) {
			t.Fatalf("missing %q in %v", want, env)
		}
	}
	if len(env) != 3 {
		t.Fatalf("nodeBuildEnv = %v, want exactly the three embed paths", env)
	}
}
