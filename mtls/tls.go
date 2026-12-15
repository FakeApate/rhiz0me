package mtls

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net/http"
	"time"
)

// carrier wraps key in a self-signed certificate; peers ignore every field except the key.
func carrier(key ed25519.PrivateKey) (tls.Certificate, error) {
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(100, 0, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func peerKey(cs tls.ConnectionState) (ed25519.PublicKey, error) {
	if len(cs.PeerCertificates) == 0 {
		return nil, errors.New("mtls: no peer certificate")
	}
	pub, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("mtls: peer key is not Ed25519")
	}
	return pub, nil
}

// ServerConfig requires a client certificate whose key is in allowed() at handshake time.
func ServerConfig(key ed25519.PrivateKey, allowed func() (Pins, error)) (*tls.Config, error) {
	cert, err := carrier(key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		// VerifyConnection also runs on resumed sessions, so revocation cannot be bypassed by a ticket.
		VerifyConnection: func(cs tls.ConnectionState) error {
			pub, err := peerKey(cs)
			if err != nil {
				return err
			}
			pins, err := allowed()
			if err != nil {
				return err
			}
			for _, p := range pins {
				if bytes.Equal(p, pub) {
					return nil
				}
			}
			return errors.New("mtls: peer key is not pinned")
		},
	}, nil
}

// ClientConfig presents key and accepts only the server key returned by server(). serverName
// only sets SNI.
func ClientConfig(key ed25519.PrivateKey, serverName string, server func() (ed25519.PublicKey, error)) (*tls.Config, error) {
	cert, err := carrier(key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ServerName:   serverName,
		// The pin check below replaces chain and hostname verification.
		InsecureSkipVerify: true,
		// VerifyConnection also runs on resumed sessions, so revocation cannot be bypassed by a ticket.
		VerifyConnection: func(cs tls.ConnectionState) error {
			pub, err := peerKey(cs)
			if err != nil {
				return err
			}
			want, err := server()
			if err != nil {
				return err
			}
			if !bytes.Equal(want, pub) {
				return errors.New("mtls: server key does not match the pin")
			}
			return nil
		},
	}, nil
}

// HTTPClient returns an HTTP/2-capable client over cfg with no overall timeout (streams are long-lived).
func HTTPClient(cfg *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: cfg, ForceAttemptHTTP2: true}}
}

// PeerName returns the pinned name whose key the connection's peer presented.
func PeerName(cs *tls.ConnectionState, pins Pins) (string, bool) {
	if cs == nil {
		return "", false
	}
	pub, err := peerKey(*cs)
	if err != nil {
		return "", false
	}
	for name, p := range pins {
		if bytes.Equal(p, pub) {
			return name, true
		}
	}
	return "", false
}
