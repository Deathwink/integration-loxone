package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// PairSetupCommunicator uses HTTP token acquisition on servers supporting
// the MFA method selector (17.3.11.18). Check before sending any login.
func (c Config) pairingCapabilities(ctx context.Context) (bool, error) {
	v, err := c.serverVersion(ctx)
	return supportsMethods(v), err
}

func (c Config) serverVersion(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.LocalURL+"/jdev/cfg/api", nil)
	if err != nil {
		return "", invalid
	}
	res, err := localHTTP.Do(req)
	if err != nil {
		return "", offline
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", serverError(res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 65536))
	if err != nil {
		return "", offline
	}
	raw, err := value(b)
	if err != nil {
		return "", err
	}
	var info struct {
		Version, Snr, SerialNumber string
		Local                      json.RawMessage
	}
	if err = decodeObject(raw, &info); err != nil {
		return "", err
	}
	if info.Local != nil {
		local, err := strconv.ParseBool(strings.Trim(string(info.Local), `"`))
		if err != nil {
			return "", protocol
		}
		if !local {
			return "", errors.New("The Miniserver detected a remote connection. Connect to its local network.")
		}
	}
	serial := info.Snr
	if serial == "" {
		serial = info.SerialNumber
	}
	normalize := strings.NewReplacer(":", "", "-", "", " ", "")
	if serial != "" && !strings.EqualFold(normalize.Replace(serial), normalize.Replace(c.SerialNr)) {
		return "", errors.New("The Miniserver serial number does not match the pairing file.")
	}
	return info.Version, nil
}

func supportsMethods(version string) bool {
	parts := strings.Split(version, ".")
	for i, min := range []int{17, 3, 11, 18} {
		if i >= len(parts) {
			return false
		}
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return false
		}
		if n != min {
			return n > min
		}
	}
	return true
}

func decodeObject(raw json.RawMessage, dst any) error {
	var text string
	if len(raw) > 0 && raw[0] == '"' {
		if json.Unmarshal(raw, &text) != nil {
			return protocol
		}
		raw = []byte(text)
		if !json.Valid(raw) {
			raw = bytes.ReplaceAll(raw, []byte("'"), []byte{'"'})
		}
	}
	if json.Unmarshal(raw, dst) != nil {
		return protocol
	}
	return nil
}

// Loxone HTTP fenc uses an independent key and IV for each request.
// Never include the request URL or server body in diagnostics.
func (c Config) encryptedHTTP(ctx context.Context, pub *rsa.PublicKey, cmd string) (json.RawMessage, error) {
	var material [50]byte
	if _, err := rand.Read(material[:]); err != nil {
		return nil, err
	}
	key, iv := material[:32], material[32:48]
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(fmt.Sprintf("%x:%x", key, iv)))
	if err != nil {
		return nil, protocol
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, protocol
	}
	data := []byte(fmt.Sprintf("salt/%x/%s", material[48:], cmd))
	data = append(data, make([]byte, (-len(data))&(aes.BlockSize-1))...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(data, data)
	encode := func(v []byte) string { return url.QueryEscape(base64.StdEncoding.EncodeToString(v)) }
	req, err := http.NewRequestWithContext(ctx, "GET", c.LocalURL+"/jdev/sys/fenc/"+encode(data)+"?sk="+encode(wrapped), nil)
	if err != nil {
		return nil, invalid
	}
	req.Header.Set("Cache-Control", "no-store")
	res, err := localHTTP.Do(req)
	if err != nil {
		return nil, offline
	}
	defer res.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, offline
	}
	return decodeHTTPReply(res.StatusCode, payload, block, iv)
}

// A non-2xx response may still carry an encrypted LL error envelope.
// Prefer its numeric code, but never turn an HTTP error into a success.
func decodeHTTPReply(status int, payload []byte, block cipher.Block, iv []byte) (json.RawMessage, error) {
	fallback := func() (json.RawMessage, error) {
		if status != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d with no details from Loxone: %w", status, serverError(status))
		}
		return nil, protocol
	}
	encrypted := !json.Valid(payload)
	if encrypted {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(payload)))
		if err != nil || len(decoded) == 0 || len(decoded)%aes.BlockSize != 0 {
			return fallback()
		}
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(decoded, decoded)
		payload = bytes.TrimRight(decoded, "\x00")
	}
	var r struct {
		LL struct {
			Code    any
			Control string
			Value   json.RawMessage
		}
	}
	if json.Unmarshal(payload, &r) != nil {
		return fallback()
	}
	code, err := strconv.Atoi(fmt.Sprint(r.LL.Code))
	if err != nil || code < 100 || code > 999 {
		return fallback()
	}
	if code >= 200 && code < 300 {
		if status != http.StatusOK || !encrypted {
			return fallback()
		}
		return r.LL.Value, nil
	}
	// Only report known operation names, never the raw control URL.
	operation := ""
	control := strings.TrimPrefix(strings.ToLower(r.LL.Control), "/")
	for _, name := range []string{"getjwt", "getkey2", "fenc", "enc"} {
		if strings.HasPrefix(control, "jdev/sys/"+name+"/") || strings.HasPrefix(control, "dev/sys/"+name+"/") || control == "dev/sys/"+name || control == "jdev/sys/"+name {
			operation = " " + name
			break
		}
	}
	return nil, fmt.Errorf("HTTP %d, Loxone%s: %w", status, operation, serverError(code))
}

func (c Config) webToken(ctx context.Context, pub *rsa.PublicKey) (string, error) {
	user := encodeUser(c.Username)
	data, err := c.encryptedHTTP(ctx, pub, "jdev/sys/getkey2/"+user)
	if err != nil {
		return "", fmt.Errorf("HTTP parameters: %w", err)
	}
	cmd, err := c.jwtCommand(data, 2)
	if err != nil {
		return "", err
	}
	data, err = c.encryptedHTTP(ctx, pub, cmd+"?method=default")
	if err != nil {
		return "", fmt.Errorf("login HTTP getjwt: %w", err)
	}
	var reply struct{ Token string }
	if decodeObject(data, &reply) != nil || reply.Token == "" || strings.ContainsAny(reply.Token, "/\r\n") {
		return "", protocol
	}
	return reply.Token, nil
}
