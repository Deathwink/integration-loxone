package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type Setup struct{ Pairing, CoreKey, LegacyHTTP, RequireTLS string }
type Credentials struct {
	Username, UUID string
	Password       string `json:",omitempty"`
	Token          string `json:",omitempty"`
}
type Config struct {
	Credentials
	LocalURL, SerialNr, DeviceID, Fingerprint string
	RequireTLS                                bool   `json:",omitempty"`
	AllowLegacyHTTP                           bool   `json:",omitempty"`
	CoreKey                                   string `json:",omitempty"`
}

var invalid = errors.New("Invalid pairing JSON. Use the original file from Loxone Config with the local Miniserver address.")
var authError = errors.New("Access denied.")
var offline = errors.New("Cannot connect to the Miniserver on the local network.")
var protocol = errors.New("Unrecognized Miniserver response.")

func (c Credentials) valid() bool {
	return validID.MatchString(c.UUID) && c.Username != "" && (c.Password != "" || c.Token != "") && !strings.ContainsAny(c.Username, "/\r\n") && !strings.ContainsAny(c.Token, "/\r\n")
}
func (s Setup) parse() (Config, error) {
	var file struct {
		Credentials
		LocalURL, SerialNr string
	}
	if json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(s.Pairing), "\ufeff")), &file) != nil || !file.valid() || file.SerialNr == "" {
		return Config{}, invalid
	}
	host := strings.TrimRight(strings.TrimSpace(file.LocalURL), "/")
	if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Config{}, invalid
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return Config{}, err
	}
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	return Config{Credentials: file.Credentials, RequireTLS: s.RequireTLS == "true", AllowLegacyHTTP: s.LegacyHTTP == "true", LocalURL: host, SerialNr: file.SerialNr, DeviceID: fmt.Sprintf("%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:]), CoreKey: strings.TrimSpace(s.CoreKey)}, nil
}

// Resolve and dial the same address. Never follow a setup file to a public server.
func localDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, offline
	}
	if ip := cloudAddress(host); ip != "" {
		host = ip
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, offline
	}
	for _, ip := range ips {
		if ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
			conn, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return conn, nil
			}
		}
	}
	return nil, offline
}

var localHTTP = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: localDial}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func value(data []byte) (json.RawMessage, error) {
	var r struct {
		LL struct {
			Code  any
			Value json.RawMessage
		}
	}
	if json.Unmarshal(data, &r) != nil {
		return nil, protocol
	}
	code, err := strconv.Atoi(fmt.Sprint(r.LL.Code))
	if err != nil || code < 100 || code > 999 {
		return nil, protocol
	}
	if code >= 200 && code < 300 {
		return r.LL.Value, nil
	}
	return nil, serverError(code)
}

// Never forward LL.value, command paths or server-supplied text to the Remote logs.
func serverError(code int) error {
	if code >= 460 && code <= 477 {
		return fmt.Errorf("%d – %w Two-step verification is required or incomplete. This driver does not support two-step verification.", code, authError)
	}
	switch code {
	case 401:
		return fmt.Errorf("401 – %w The Miniserver rejected the credentials or the encrypted request.", authError)
	case 403:
		return fmt.Errorf("403 – %w This operation is forbidden.", authError)
	case 410:
		return fmt.Errorf("410 – %w This code has already been used. Generate a new one in Loxone Config.", authError)
	case 412:
		return fmt.Errorf("412 – %w Check the tablet permissions in Loxone Config.", authError)
	case 423:
		return fmt.Errorf("423 – %w Check the user account status in Loxone Config.", authError)
	case 429:
		return errors.New("429 – Too many requests. Wait before trying again.")
	default:
		return fmt.Errorf("Miniserver %d – %w", code, protocol)
	}
}

func publicKey(ctx context.Context, host string) (*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", host+"/jdev/sys/getPublicKey", nil)
	if err != nil {
		return nil, invalid
	}
	res, err := localHTTP.Do(req)
	if err != nil {
		var certErr *tls.CertificateVerificationError
		if errors.As(err, &certErr) {
			return nil, untrustedTLS
		}
		return nil, offline
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, serverError(res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return nil, offline
	}
	data, err := value(b)
	if err != nil {
		return nil, err
	}
	var pem string
	if json.Unmarshal(data, &pem) != nil {
		return nil, protocol
	}
	for _, tag := range []string{"CERTIFICATE", "PUBLIC KEY"} {
		pem = strings.ReplaceAll(strings.ReplaceAll(pem, "-----BEGIN "+tag+"-----", ""), "-----END "+tag+"-----", "")
	}
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pem))
	if err != nil {
		return nil, protocol
	}
	k, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		cert, e := x509.ParseCertificate(der)
		if e != nil {
			return nil, protocol
		}
		k = cert.PublicKey
	}
	key, ok := k.(*rsa.PublicKey)
	if !ok {
		return nil, protocol
	}
	return key, nil
}

type session struct {
	versionOnce          sync.Once
	serial, firmware     string
	folders              map[string]serviceFolder
	cameraBlock          cipher.Block
	cameraIV, cameraSalt []byte
	serverURL            string
	results              map[string]string
	history              chan historyRequest
	tracks               map[string]audioInfo
	poll                 map[string]time.Time
	restoreVolume        map[string]float64
	ws                   *websocket.Conn
	replies              chan []byte
	done                 chan struct{}
	dirty                chan struct{}
	mu                   sync.RWMutex
	states               map[string]float64
	texts                map[string]string
}

// Incoming status frames can interleave with a command response. One caller
// serializes requests, the reader only routes payloads and updates the cache.
func (s *session) read() {
	defer close(s.done)
	defer s.ws.Close()
	kind := byte(0)
	pending := false
	for {
		s.ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		typ, data, err := s.ws.ReadMessage()
		if err != nil {
			return
		}
		if !pending && typ == websocket.BinaryMessage && len(data) >= 8 && data[0] == 3 {
			if data[2]&0x80 != 0 {
				continue
			}
			kind = data[1]
			if kind == 5 {
				return
			}
			if binary.LittleEndian.Uint32(data[4:]) == 0 && kind == 1 {
				select {
				case s.replies <- nil:
				default:
					return
				}
				kind = 0
				continue
			}
			if binary.LittleEndian.Uint32(data[4:]) == 0 {
				kind = 0
				continue
			}
			if len(data) == 8 {
				pending = true
				continue
			}
			data = data[8:]
		}
		pending = false
		switch kind {
		case 0, 1:
			select {
			case s.replies <- data:
			default:
				return
			}
		case 2, 3:
			s.mu.Lock()
			if kind == 3 {
				s.readTexts(data)
			} else {
				for len(data) >= 24 {
					le := binary.LittleEndian
					id := stateID(data)
					s.states[id] = math.Float64frombits(le.Uint64(data[16:]))
					data = data[24:]
				}
			}
			s.mu.Unlock()
			select {
			case s.dirty <- struct{}{}:
			default:
			}
		}
		kind = 0
	}
}
func (s *session) request(ctx context.Context, cmd string) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, offline
	}
	s.ws.SetWriteDeadline(time.Now().Add(4 * time.Second))
	if s.ws.WriteMessage(websocket.TextMessage, []byte(cmd)) != nil {
		s.ws.Close()
		return nil, offline
	}
	select {
	case data := <-s.replies:
		return data, nil
	case <-s.done:
		return nil, offline
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
	}
	s.ws.Close()
	return nil, offline
}
func (s *session) call(ctx context.Context, cmd string) (json.RawMessage, error) {
	b, err := s.request(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return value(b)
}

func encodeUser(name string) string { return strings.ReplaceAll(url.QueryEscape(name), "+", "%20") }

func (c Config) jwtCommand(data json.RawMessage, permission int) (string, error) {
	var k struct{ Key, Salt, HashAlg string }
	if decodeObject(data, &k) != nil || k.Salt == "" {
		return "", protocol
	}
	challenge, err := hex.DecodeString(k.Key)
	if err != nil || len(challenge) == 0 {
		return "", protocol
	}
	algorithm := sha256.New
	switch strings.ToUpper(k.HashAlg) {
	case "SHA1", "":
		algorithm = sha1.New
	case "SHA256":
	default:
		return "", protocol
	}
	digest := algorithm()
	fmt.Fprintf(digest, "%s:%s", c.Password, k.Salt)
	sig := hmac.New(algorithm, challenge)
	fmt.Fprintf(sig, "%s:%X", c.Username, digest.Sum(nil))
	return fmt.Sprintf("jdev/sys/getjwt/%x/%s/%d/%s/UCRemote", sig.Sum(nil), encodeUser(c.Username), permission, c.DeviceID), nil
}

// Use the Miniserver's key exchange and encrypted initial login as in loxli.
// A temporary pairing login asks for WEB rights, the managed session for APP.
func (c *Config) login(ctx context.Context, permission int) (*session, error) {
	pub, err := c.serverKey(ctx)
	if err != nil {
		return nil, fmt.Errorf("public key: %w", err)
	}
	fingerprint := fmt.Sprintf("%x", sha256.Sum256(x509.MarshalPKCS1PublicKey(pub)))
	if c.Fingerprint != "" && c.Fingerprint != fingerprint {
		return nil, errors.New("The Miniserver public key has changed. Verify the device before pairing again.")
	}
	c.Fingerprint = fingerprint
	// One login path per attempt. Never retry a rejected credential.
	token := c.Token
	if permission == 2 && token == "" {
		modern, err := c.pairingCapabilities(ctx)
		if err != nil {
			return nil, fmt.Errorf("Miniserver identity: %w", err)
		}
		if modern {
			token, err = c.webToken(ctx, pub)
			if err != nil {
				return nil, err
			}
		}
	}
	material := make([]byte, 48)
	if _, err = rand.Read(material); err != nil {
		return nil, err
	}
	key, iv := material[:32], material[32:]
	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(fmt.Sprintf("%x:%x", key, iv)))
	if err != nil {
		return nil, protocol
	}
	d := websocket.Dialer{NetDialContext: localDial, HandshakeTimeout: 6 * time.Second, Subprotocols: []string{"remotecontrol"}}
	ws, response, err := d.DialContext(ctx, "ws"+strings.TrimPrefix(c.LocalURL, "http")+"/ws/rfc6455", nil)
	if err != nil {
		if response != nil {
			return nil, fmt.Errorf("WebSocket HTTP: %w", serverError(response.StatusCode))
		}
		return nil, fmt.Errorf("WebSocket: %w", offline)
	}
	ws.SetReadLimit(16 << 20)
	s := &session{serial: c.SerialNr, ws: ws, replies: make(chan []byte, 1), done: make(chan struct{}), dirty: make(chan struct{}, 1), states: map[string]float64{}}
	go s.read()
	success := false
	defer func() {
		if !success {
			ws.Close()
		}
	}()
	if _, err = s.call(ctx, "jdev/sys/keyexchange/"+base64.StdEncoding.EncodeToString(encrypted)); err != nil {
		return nil, fmt.Errorf("key exchange: %w", err)
	}
	user := encodeUser(c.Username)
	method := "authwithtoken"
	cmd := "authwithtoken/" + token + "/" + user
	if token == "" {
		method = "getjwt"
		data, err := s.call(ctx, "jdev/sys/getkey2/"+user)
		if err != nil {
			return nil, fmt.Errorf("login parameters: %w", err)
		}
		cmd, err = c.jwtCommand(data, permission)
		if err != nil {
			return nil, err
		}
	}
	salt := make([]byte, 8)
	if _, err = rand.Read(salt); err != nil {
		return nil, err
	}
	raw := []byte(fmt.Sprintf("salt/%x/%s", salt, cmd))
	raw = append(raw, make([]byte, aes.BlockSize-len(raw)%aes.BlockSize)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, protocol
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(raw, raw)
	if _, err = s.call(ctx, "jdev/sys/enc/"+url.QueryEscape(base64.StdEncoding.EncodeToString(raw))); err != nil {
		return nil, fmt.Errorf("login %s: %w", method, err)
	}
	s.cameraBlock, s.cameraIV, s.cameraSalt, s.serverURL = block, iv, salt, c.LocalURL
	success = true
	return s, nil
}

func (c Config) pair(ctx context.Context) (Config, error) {
	// PairSetupCommunicator.send uses the one-time password for the
	// local WEB login, even when the file also contains a token.
	if c.Password != "" {
		c.Token = ""
	}
	s, err := c.login(ctx, 2)
	if err != nil {
		return Config{}, err
	}
	defer s.ws.Close()
	device, _ := json.Marshal(M{"type": "application", "model": "Remote Two", "platform": "Linux", "deviceId": c.DeviceID})
	data, err := s.request(ctx, "jdev/sps/apppairing/replace/"+c.UUID+"/"+string(device))
	if err != nil {
		return Config{}, fmt.Errorf("tablet registration: %w", err)
	}
	managed, err := c.pairingReply(data, device)
	if err != nil {
		return Config{}, fmt.Errorf("tablet registration: %w", err)
	}
	c.Credentials = managed
	return c.minimal(), nil
}

// The pairing service can return a direct object instead of an LL envelope.
// Keep this exception local to replace, and never accept a rejected envelope.
func (c Config) pairingReply(data, device []byte) (Credentials, error) {
	data = bytes.TrimSpace(data)
	if !json.Valid(data) && len(device) > 0 {
		// Some responses echo the JSON argument verbatim inside LL.control.
		// Repair only the exact command we sent, preserving the status and value.
		echo := []byte("dev/sps/apppairing/replace/" + c.UUID + "/" + string(device))
		data = bytes.Replace(data, echo, []byte("dev/sps/apppairing/replace"), 1)
	}
	var top struct{ LL, Code json.RawMessage }
	if len(data) > 0 && data[0] == '"' {
		var inner string
		if json.Unmarshal(data, &inner) != nil {
			return Credentials{}, protocol
		}
		data = []byte(inner)
	}
	if json.Unmarshal(data, &top) != nil {
		return Credentials{}, errors.New("Invalid JSON in the tablet registration response.")
	}
	if top.Code != nil {
		var code any
		if json.Unmarshal(top.Code, &code) != nil {
			return Credentials{}, protocol
		}
		n, err := strconv.Atoi(fmt.Sprint(code))
		if err != nil || n < 100 || n > 999 {
			return Credentials{}, protocol
		}
		if n < 200 || n >= 300 {
			return Credentials{}, serverError(n)
		}
	}
	if top.LL != nil {
		raw, err := value(data)
		if err != nil {
			return Credentials{}, err
		}
		data = raw
	}
	var reply struct {
		Credentials
		DeviceID string
	}
	if decodeObject(data, &reply) != nil || !reply.valid() {
		return Credentials{}, errors.New("Missing or invalid tablet credentials.")
	}
	if !strings.EqualFold(reply.UUID, c.UUID) || (reply.DeviceID != "" && !strings.EqualFold(reply.DeviceID, c.DeviceID)) {
		return Credentials{}, errors.New("The response is for a different tablet or device.")
	}
	return reply.Credentials, nil
}

func stateID(data []byte) string {
	le := binary.LittleEndian
	return fmt.Sprintf("%08x-%04x-%04x-%x", le.Uint32(data), le.Uint16(data[4:]), le.Uint16(data[6:]), data[8:16])
}

func (s *session) watchTexts(items Catalog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.texts = map[string]string{}
	for _, e := range items {
		if e.panel == "intercom" {
			for _, key := range []string{"answers", "lastBellTimestamp", "lastBellEvents"} {
				if id := e.refs[key]; id != "" {
					s.texts[id] = ""
				}
			}
		}
		if e.Kind == "media_player" {
			for _, id := range e.refs {
				s.texts[id] = ""
			}
		}
		if e.Kind == "select" || e.color != "" {
			for _, id := range []string{e.pos, e.moods} {
				if id != "" {
					s.texts[id] = ""
				}
			}
		}
	}
}

// Type 3 records contain state UUID, icon UUID, byte length and padded UTF-8.
// Called under mu. Only retain the states referenced by lights, scenes and audio zones.
func (s *session) readTexts(data []byte) {
	for len(data) >= 36 {
		n := int(binary.LittleEndian.Uint32(data[32:36]))
		padded := (n + 3) &^ 3
		if padded > len(data)-36 {
			return
		}
		id := stateID(data)
		if _, ok := s.texts[id]; ok {
			s.texts[id] = string(data[36 : 36+n])
		}
		data = data[36+padded:]
	}
}
