// Package mtlstest serves handlers over pinned mTLS for operator tests and supplies the
// matching client identity. It is a test helper; production code never imports it.
package mtlstest

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fakeapate/rhiz0me/mtls"
	"github.com/fakeapate/rhiz0me/operator/internal/identity"
)

// ID is the operator identity every test server pins; it also pins the test server key as
// both the factory and the monitor.
var ID identity.Identity

var serverKey ed25519.PrivateKey

func init() {
	serverPub, serverPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	serverKey = serverPriv
	ID = identity.Identity{Name: "test", Key: clientPriv, FactoryPub: serverPub, MonitorPub: serverPub}
}

// Start serves h over TLS, accepting only ID, and returns the https base URL.
func Start(t *testing.T, h http.Handler) string {
	t.Helper()
	return StartWith(t, h, func() (mtls.Pins, error) {
		return mtls.Pins{ID.Name: ID.Key.Public().(ed25519.PublicKey)}, nil
	}, nil).URL
}

// StartWith serves h over TLS accepting the keys allowed returns. A non-nil guard tracks the
// server's connections so a test can revoke them.
func StartWith(t *testing.T, h http.Handler, allowed func() (mtls.Pins, error), guard *mtls.Guard) *httptest.Server {
	t.Helper()
	cfg, err := mtls.ServerConfig(serverKey, allowed)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(h)
	ts.EnableHTTP2 = true
	ts.TLS = cfg
	if guard != nil {
		ts.Config.ConnState = guard.ConnState
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}
