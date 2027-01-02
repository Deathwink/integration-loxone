package main

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestVerifiedUpgrade(t *testing.T) {
	var key string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jdev/sys/getPublicKey":
			fmt.Fprintf(w, `{"LL":{"Code":200,"value":"%s"}}`, key)
		case "/jdev/cfg/api":
			fmt.Fprint(w, `{"LL":{"Code":200,"value":{"snr":"ABC","version":"17.3.11.23"}}}`)
		case "/ws/rfc6455":
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			conn.ReadMessage()
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	der, err := x509.MarshalPKIXPublicKey(srv.Certificate().PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	key = base64.StdEncoding.EncodeToString(der)
	c := Config{LocalURL: strings.Replace(srv.URL, "https:", "http:", 1)}
	if _, err = c.serverKey(context.Background()); !errors.Is(err, untrustedTLS) {
		t.Fatal("expected certificate rejection", err)
	}
	// The TLS-only fixture rejects the permitted plaintext attempt with HTTP 400.
	legacy := c
	legacy.AllowLegacyHTTP = true
	if _, err = legacy.serverKey(context.Background()); err == nil || errors.Is(err, untrustedTLS) || legacy.LocalURL != c.LocalURL {
		t.Fatal("unexpected legacy behavior", err)
	}
	strict := Config{LocalURL: srv.URL, AllowLegacyHTTP: true}
	if _, err = strict.serverKey(context.Background()); !errors.Is(err, untrustedTLS) {
		t.Fatal("HTTPS must always fail closed", err)
	}
	if strict.minimal().AllowLegacyHTTP {
		t.Fatal("legacy exception persisted for HTTPS")
	}
	old := localHTTP
	defer func() { localHTTP = old }()
	localHTTP = srv.Client()
	if _, err = c.serverKey(context.Background()); err != nil || c.LocalURL != srv.URL {
		t.Fatal("upgrade", err)
	}
	dial := websocket.Dialer{TLSClientConfig: localHTTP.Transport.(*http.Transport).TLSClientConfig}
	ws, _, err := dial.Dial("wss"+strings.TrimPrefix(c.LocalURL, "https")+"/ws/rfc6455", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	d := dashboard{link: &session{ws: ws, serial: "ABC", serverURL: c.LocalURL, done: make(chan struct{})}}
	v := d.connection()
	if v["protocol"] != "WSS" || !strings.HasPrefix(v["tls"].(string), "TLS") || v["firmware"] != "17.3.11.23" {
		t.Fatal(v)
	}
	close(d.link.done)
	if d.connection() != nil {
		t.Fatal("stale connection")
	}
}
func TestMinimalCredentials(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("UC_TOKENS_HOME", dir)
	if externalCoreKey() != "" {
		t.Fatal("missing key")
	}
	c := Config{CoreKey: "sample-key", Credentials: Credentials{Token: "token-only", Password: "redundant-password"}}
	if c.minimal().CoreKey != c.CoreKey {
		t.Fatal("lost local key")
	}
	if err := os.WriteFile(filepath.Join(dir, "core-api"), []byte("sample-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "tablet.json")
	if err := save(path, c); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), "sample-key") || strings.Contains(string(data), "redundant-password") || !strings.Contains(string(data), "token-only") {
		t.Fatal("credential minimization")
	}
	c.Token = ""
	if c.minimal().Password == "" {
		t.Fatal("lost password-only credential")
	}
}
