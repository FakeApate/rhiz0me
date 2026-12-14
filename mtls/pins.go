package mtls

import (
	"bufio"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
)

// Pins maps a peer name to its pinned public key.
type Pins map[string]ed25519.PublicKey

// FormatPin renders one pin line: "<name> <base64 public key>".
func FormatPin(name string, pub ed25519.PublicKey) string {
	return name + " " + base64.StdEncoding.EncodeToString(pub)
}

// ParsePins reads pin lines, logging and skipping bad ones so a single bad line never locks
// out the rest. The first of a duplicate name wins.
func ParsePins(r io.Reader, logf func(string, ...any)) Pins {
	pins := Pins{}
	sc := bufio.NewScanner(r)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		name, enc, ok := strings.Cut(line, " ")
		if !ok {
			logf("mtls: pin line %d: want \"<name> <key>\"", n)
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
		if err != nil || len(raw) != ed25519.PublicKeySize {
			logf("mtls: pin line %d (%s): not a base64 32-byte key", n, name)
			continue
		}
		if _, dup := pins[name]; dup {
			logf("mtls: pin line %d: duplicate name %s ignored", n, name)
			continue
		}
		pins[name] = ed25519.PublicKey(raw)
	}
	return pins
}

// ReadPins merges the pin files in order; a missing file counts as empty. Earlier files win
// on duplicate names. Bad lines are skipped silently here; callers that need logs use ParsePins.
func ReadPins(paths ...string) (Pins, error) {
	out := Pins{}
	for _, p := range paths {
		f, err := os.Open(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		pins := ParsePins(f, func(string, ...any) {})
		f.Close()
		for k, v := range pins {
			if _, ok := out[k]; !ok {
				out[k] = v
			}
		}
	}
	return out, nil
}
