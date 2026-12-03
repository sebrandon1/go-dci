package lib

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The client relies on Go's TLS defaults for post-quantum key exchange.
// Go 1.27's Transport.Clone materializes a TLSClientConfig, so this checks the
// settings that would drop ML-KEM rather than nil-ness: a CurvePreferences list
// without tls.X25519MLKEM768, or a MinVersion above TLS 1.3.
func TestPQCDefaultTransportUsesGoTLSDefaults(t *testing.T) {
	client := NewClient("testAccessKey", "testSecretKey")

	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.httpClient.Transport)
	}
	tc := transport.TLSClientConfig
	if tc == nil {
		return // Go defaults, nothing overriding the PQ group
	}
	if tc.InsecureSkipVerify {
		t.Fatal("client disables certificate verification")
	}
	if tc.MinVersion > tls.VersionTLS13 {
		t.Fatalf("client sets MinVersion %s, which excludes TLS 1.3 and the PQ group", tls.VersionName(tc.MinVersion))
	}
	if len(tc.CurvePreferences) > 0 {
		for _, c := range tc.CurvePreferences {
			if c == tls.X25519MLKEM768 {
				return
			}
		}
		t.Fatal("client overrides CurvePreferences without tls.X25519MLKEM768, which drops ML-KEM")
	}
}

// Catches a downgrade from the go.mod go directive or GODEBUG=tlsmlkem=0.
func TestPQCDefaultTLSNegotiatesMLKEM(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())

	conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "example.com"})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()

	state := conn.ConnectionState()
	if state.Version != tls.VersionTLS13 {
		t.Fatalf("negotiated %s, want TLS 1.3", tls.VersionName(state.Version))
	}
	if got := state.CurveID; got != tls.X25519MLKEM768 {
		t.Fatalf("negotiated key exchange %v, want X25519MLKEM768", got)
	}
}
