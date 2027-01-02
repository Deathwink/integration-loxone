package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestCloudLocal(t *testing.T) {
	const serial = "50:4F:94:AB:CD:EF"
	const host = "127-0-0-1.504f94abcdef.dyndns.loxonecloud.com"
	if cloudHost(net.ParseIP("192.168.1.47"), serial) != "192-168-1-47.504f94abcdef.dyndns.loxonecloud.com" || cloudAddress(host) != "127.0.0.1" || cloudAddress("8-8-8-8.504f94abcdef.dyndns.loxonecloud.com") != "" {
		t.Fatal("LAN mapping")
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"*.504f94abcdef.dyndns.loxonecloud.com"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.ServerName != host || !strings.HasPrefix(r.Host, host+":") {
			t.Error("wrong TLS identity")
		}
		switch r.URL.Path {
		case "/jdev/sys/getPublicKey":
			fmt.Fprintf(w, `{"LL":{"Code":200,"value":"%s"}}`, base64.StdEncoding.EncodeToString(pub))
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
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	defer srv.Close()
	clientTLS := &tls.Config{RootCAs: roots}
	old := localHTTP
	tr := &http.Transport{DialContext: localDial, TLSClientConfig: clientTLS}
	localHTTP = &http.Client{Transport: tr, CheckRedirect: old.CheckRedirect}
	defer func() { tr.CloseIdleConnections(); localHTTP = old }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := Config{LocalURL: strings.Replace(srv.URL, "https:", "http:", 1), SerialNr: serial}
	wrong := c
	wrong.SerialNr = "504f94000000"
	wrong.RequireTLS = true
	wrong.AllowLegacyHTTP = true
	if _, err = wrong.serverKey(ctx); !errors.Is(err, untrustedTLS) {
		t.Fatal("wrong serial accepted", err)
	}
	if _, err = c.serverKey(ctx); err != nil || !strings.HasPrefix(c.LocalURL, "https://"+host+":") {
		t.Fatal("local upgrade", err)
	}
	if _, err = c.serverKey(ctx); err != nil {
		t.Fatal("reconnect", err)
	}
	dial := websocket.Dialer{NetDialContext: localDial, TLSClientConfig: clientTLS}
	ws, _, err := dial.DialContext(ctx, "wss"+strings.TrimPrefix(c.LocalURL, "https")+"/ws/rfc6455", nil)
	if err != nil {
		t.Fatal(err)
	}
	ws.Close()
}

func TestRequireTLSWithBareIP(t *testing.T) {
	c, err := (Setup{Pairing: `{"localUrl":"192.168.1.47","serialNr":"504F94ABCDEF","username":"tablet","password":"example","uuid":"abc"}`, RequireTLS: "true", LegacyHTTP: "true"}).parse()
	if err != nil || !c.RequireTLS || c.minimal().AllowLegacyHTTP {
		t.Fatal("TLS setting not enforced")
	}
}
