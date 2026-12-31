package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

// Fixture calculated independently using Python hashlib and hmac.
const fixtureJWT = "jdev/sys/getjwt/db0f420c5fd3017454087b9dea91fb5b9fbef99b038351acc31de314859ce20b/remote/2/"

type mockKey struct {
	block cipher.Block
	iv    []byte
}

func testSession(t *testing.T, private *rsa.PrivateKey, wire string) mockKey {
	encrypted, err := base64.StdEncoding.DecodeString(wire)
	if err != nil {
		t.Error("bad key base64")
		return mockKey{}
	}
	plain, err := rsa.DecryptPKCS1v15(rand.Reader, private, encrypted)
	if err != nil || len(plain) != 97 || plain[64] != ':' {
		t.Error("invalid key exchange")
		return mockKey{}
	}
	key, _ := hex.DecodeString(string(plain[:64]))
	iv, _ := hex.DecodeString(string(plain[65:]))
	block, err := aes.NewCipher(key)
	if err != nil || len(iv) != 16 {
		t.Error("bad key size")
		return mockKey{}
	}
	return mockKey{block, iv}
}

func (k mockKey) command(t *testing.T, wire string) string {
	data, err := base64.StdEncoding.DecodeString(wire)
	if err != nil || k.block == nil || len(data)%16 != 0 {
		t.Error("invalid command frame")
		return ""
	}
	cipher.NewCBCDecrypter(k.block, k.iv).CryptBlocks(data, data)
	parts := strings.SplitN(string(bytes.TrimRight(data, "\x00")), "/", 3)
	if len(parts) != 3 || parts[0] != "salt" || parts[1] == "" {
		t.Error("invalid command prefix")
		return ""
	}
	return parts[2]
}
func (k mockKey) reply(w http.ResponseWriter, text string) {
	if k.block == nil {
		return
	}
	data := []byte(text)
	data = append(data, make([]byte, (16-len(data)%16)%16)...)
	cipher.NewCBCEncrypter(k.block, k.iv).CryptBlocks(data, data)
	fmt.Fprint(w, base64.StdEncoding.EncodeToString(data))
}
func checkJWT(t *testing.T, cmd, suffix string) {
	if !strings.HasPrefix(cmd, fixtureJWT) || !strings.HasSuffix(cmd, "/UCRemote"+suffix) || len(cmd) != len(fixtureJWT)+35+len("/UCRemote"+suffix) {
		t.Error("incorrect JWT request")
	}
}
func checkWSLogin(t *testing.T, k mockKey, wire string, modern bool) {
	encoded, err := url.PathUnescape(wire)
	if err != nil {
		t.Error("bad escaping")
		return
	}
	cmd := k.command(t, encoded)
	if modern && strings.HasPrefix(cmd, "jdev/sys/getjwt/26eae14de66c52884269bacd353cb85135781ee69483bebade37e0bad072d629/tablet/4/") && strings.HasSuffix(cmd, "/UCRemote") {
		return
	}
	switch cmd {
	case "authwithtoken/managed-token/tablet", "authwithtoken/temporary-token/remote":
		return
	case "authwithtoken/web-token/remote":
		if !modern {
			t.Error("unexpected token")
		}
		return
	}
	if modern {
		t.Error("unexpected WebSocket password login")
		return
	}
	checkJWT(t, cmd, "")
}
func TestFirmwareThreshold(t *testing.T) {
	for v, want := range map[string]bool{"17.3.11.17": false, "17.3.11.18": true, "17.3.12.1": true, "18.0.0.0": true, "16.9.9.99": false} {
		if supportsMethods(v) != want {
			t.Fatal(v)
		}
	}
}

func TestRejectedWebTokenStopsPairing(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&private.PublicKey)
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/jdev/sys/getPublicKey":
			fmt.Fprintf(w, `{"LL":{"Code":200,"value":"%s"}}`, base64.StdEncoding.EncodeToString(der))
		case r.URL.Path == "/jdev/cfg/api":
			fmt.Fprint(w, `{"LL":{"Code":200,"value":{"version":"17.3.11.18","local":1}}}`)
		case strings.HasPrefix(r.URL.Path, "/jdev/sys/fenc/"):
			k := testSession(t, private, r.URL.Query().Get("sk"))
			cmd := k.command(t, strings.TrimPrefix(r.URL.Path, "/jdev/sys/fenc/"))
			if cmd == "jdev/sys/getkey2/remote" {
				k.reply(w, `{"LL":{"Code":200,"value":{"key":"0011","salt":"abc","hashAlg":"SHA256"}}}`)
				return
			}
			attempts.Add(1)
			checkJWT(t, cmd, "?method=default")
			w.WriteHeader(401)
			k.reply(w, `{"LL":{"Code":"461","control":"dev/sys/getjwt/private-data","value":"private-data"}}`)
		default:
			t.Error("unexpected request after denial")
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := Config{Credentials: Credentials{Username: "remote", Password: "one-time-secret", UUID: "tab"}, DeviceID: "00000001-0000-0000-0000000000000000", LocalURL: server.URL}
	_, err = c.pair(context.Background())
	if !errors.Is(err, authError) || !strings.Contains(err.Error(), "HTTP 401, Loxone getjwt: 461") || strings.Contains(err.Error(), "private-data") || attempts.Load() != 1 {
		t.Fatal("incorrect rejection handling")
	}
}

func TestHTTPFailureDetails(t *testing.T) {
	for _, test := range []struct {
		status     int
		body, want string
	}{
		{401, "", "HTTP 401 with no details"},
		{401, `{"LL":{"Code":401,"control":"jdev/sys/fenc/private-data"}}`, "HTTP 401, Loxone fenc: 401"},
		{200, `{"LL":{"Code":"401","value":"private-data"}}`, "HTTP 200, Loxone: 401"},
		{401, `{"LL":{"Code":200,"value":"private-data"}}`, "HTTP 401 with no details"},
		{403, `{"LL":{"Code":423,"control":"private-data"}}`, "HTTP 403, Loxone: 423"},
	} {
		block, _ := aes.NewCipher(make([]byte, 32))
		data, err := decodeHTTPReply(test.status, []byte(test.body), block, make([]byte, 16))
		if data != nil || !errors.Is(err, authError) || !strings.Contains(err.Error(), test.want) || strings.Contains(err.Error(), "private-data") {
			t.Errorf("unexpected result for %s", test.want)
		}
	}
}

// Synthetic six-field export. The username and the tablet UUID are distinct.
// The expected value was computed independently with Python hashlib/hmac.
func TestManagedTabletUUIDLogin(t *testing.T) {
	if !supportsMethods("17.3.11.23") {
		t.Fatal("unexpected login flow")
	}
	c, err := (Setup{Pairing: `{"username":"A1b2c3D4-1234-5678-90ab-1234567890ab","password":"Pass1234","uuid":"00aabbcc-1234-5678-90ab-1234567890ab","localUrl":"192.168.1.2","remoteUrl":"","serialNr":"AABBCCDDEEFF"}`}).parse()
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := c.jwtCommand([]byte(`{"key":"00112233445566778899aabbccddeeff","salt":"abc","hashAlg":"SHA256"}`), 2)
	if err != nil {
		t.Fatal(err)
	}
	if cmd != "jdev/sys/getjwt/9cf8ad64db0890272f7618c210c63893df2d282e10c7d627eef4bc44590e1942/A1b2c3D4-1234-5678-90ab-1234567890ab/2/"+c.DeviceID+"/UCRemote" {
		t.Fatal("unexpected managed tablet login")
	}
}
