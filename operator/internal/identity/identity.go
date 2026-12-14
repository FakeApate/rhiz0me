// Package identity is the operator's compiled-in mTLS identity: its name, its private key and
// the pinned Factory and Monitor public keys. minted.go holds the values.
package identity

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
)

// ErrNoIdentity reports a binary built without a minted identity.
var ErrNoIdentity = errors.New("this operatorctl carries no identity; mint one with `registry operators mint`")

// Identity is what the operator presents to, and expects from, the Factory and Monitor.
type Identity struct {
	Name                   string
	Key                    ed25519.PrivateKey
	FactoryPub, MonitorPub ed25519.PublicKey
}

// FactoryAddr is the minted Factory address, or "" when none is compiled in.
func FactoryAddr() string { return mintedFactoryAddr }

// MonitorAddr is the minted Monitor address, or "" when none is compiled in.
func MonitorAddr() string { return mintedMonitorAddr }

// Load decodes the compiled-in identity. It returns ErrNoIdentity when no key is compiled in.
func Load() (Identity, error) {
	if mintedKey == "" {
		return Identity{}, ErrNoIdentity
	}
	key, err := decode("key", mintedKey, ed25519.PrivateKeySize)
	if err != nil {
		return Identity{}, err
	}
	fpub, err := decode("factory key", mintedFactoryPub, ed25519.PublicKeySize)
	if err != nil {
		return Identity{}, err
	}
	mpub, err := decode("monitor key", mintedMonitorPub, ed25519.PublicKeySize)
	if err != nil {
		return Identity{}, err
	}
	return Identity{Name: mintedName, Key: key, FactoryPub: fpub, MonitorPub: mpub}, nil
}

func decode(what, enc string, size int) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(b) != size {
		return nil, fmt.Errorf("identity: embedded %s is not a base64 %d-byte value", what, size)
	}
	return b, nil
}
