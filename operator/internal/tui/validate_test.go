package tui

import "testing"

func TestValidPort(t *testing.T) {
	for _, c := range []struct {
		key  string
		mgmt int
		want string
		ok   bool
	}{
		{"0080", 8081, "80", true},
		{"+9000", 80, "9000", true},
		{"8080", 80, "8080", true},
		{"80", 80, "", false},
		{"080", 80, "", false},
		{"8081", 8081, "", false},
		{"web", 80, "", false},
		{"0", 80, "", false},
		{"70000", 80, "", false},
	} {
		got, err := validPort(c.key, c.mgmt)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("validPort(%q,%d) = %q, %v", c.key, c.mgmt, got, err)
		}
	}
}

func TestValidTarget(t *testing.T) {
	for target, ok := range map[string]bool{
		"127.0.0.1:3000":         true,
		"http://127.0.0.1:3000":  true,
		"http://[::1]:80":        true,
		"https://127.0.0.1:3000": false,
		"127.0.0.1":              false,
		":3000":                  false,
		"127.0.0.1:web":          false,
		"127.0.0.1:70000":        false,
	} {
		if err := validTarget(target); (err == nil) != ok {
			t.Errorf("validTarget(%q) = %v, want ok=%v", target, err, ok)
		}
	}
}

func TestValidInventoryPath(t *testing.T) {
	if validInventoryPath("  ", nil) == nil {
		t.Error("blank accepted")
	}
	if validInventoryPath("/a", []string{"/a"}) == nil {
		t.Error("duplicate accepted")
	}
	if err := validInventoryPath("/b", []string{"/a"}); err != nil {
		t.Error(err)
	}
}
