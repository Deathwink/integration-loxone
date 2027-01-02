package main

import (
	"context"
	"crypto/rsa"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var untrustedTLS = errors.New("Untrusted Miniserver TLS certificate. Check the hostname, certificate chain and remote clock.")

// Loxone's CloudDNS certificate covers the per-device DNS name, not the
// LAN IP. Keep that name for Host, SNI and verification. Only the TCP dial
// uses the embedded IP (Communicating with the Miniserver v17, p. 10).
const cloudSuffix = ".dyndns.loxonecloud.com"

var serialPattern = regexp.MustCompile(`^[0-9a-f]{12}$`)

func cloudHost(ip net.IP, serial string) string {
	serial = strings.ToLower(strings.NewReplacer(":", "", "-", "", " ", "").Replace(serial))
	if ip == nil || !serialPattern.MatchString(serial) || !(ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()) {
		return ""
	}
	label := strings.NewReplacer(".", "-", ":", "-").Replace(ip.String())
	if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return ""
	}
	return label + "." + serial + cloudSuffix
}

func cloudAddress(host string) string {
	host = strings.ToLower(host)
	prefix, ok := strings.CutSuffix(host, cloudSuffix)
	if !ok {
		return ""
	}
	label, serial, ok := strings.Cut(prefix, ".")
	if !ok || !serialPattern.MatchString(serial) {
		return ""
	}
	for _, sep := range []string{".", ":"} {
		ip := net.ParseIP(strings.ReplaceAll(label, "-", sep))
		if ip != nil && cloudHost(ip, serial) == host {
			return ip.String()
		}
	}
	return ""
}

// Probe only the public key endpoint, without sending any login material.
// Once HTTPS is selected, never retry a failed login over plaintext.
func (c *Config) serverKey(ctx context.Context) (*rsa.PublicKey, error) {
	u, err := url.Parse(c.LocalURL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, invalid
	}
	strict := u.Scheme == "https" || c.RequireTLS
	if u.Scheme == "http" && u.Port() == "80" {
		u.Host = strings.TrimSuffix(u.Host, ":80")
	}
	u.Scheme = "https"
	probe := ctx
	if !strict {
		var cancel context.CancelFunc
		probe, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	if host := cloudHost(net.ParseIP(u.Hostname()), c.SerialNr); host != "" {
		target := *u
		target.Host = host
		if port := u.Port(); port != "" {
			target.Host = net.JoinHostPort(host, port)
		}
		key, cloudErr := publicKey(probe, target.String())
		if cloudErr == nil {
			c.LocalURL = target.String()
			return key, nil
		}
		if !errors.Is(cloudErr, untrustedTLS) && !errors.Is(cloudErr, offline) {
			return nil, cloudErr
		}
		// A custom certificate may cover the literal IP instead.
		err = cloudErr
	}
	key, directErr := publicKey(probe, u.String())
	if directErr == nil {
		c.LocalURL = u.String()
		return key, nil
	}
	if errors.Is(err, untrustedTLS) && errors.Is(directErr, offline) {
		directErr = err
	}
	legacy := c.AllowLegacyHTTP && errors.Is(directErr, untrustedTLS)
	if strict || (!errors.Is(directErr, offline) && !legacy) || ctx.Err() != nil {
		return nil, directErr
	}
	return publicKey(ctx, c.LocalURL)
}

// The system provides credential files read-only. Never copy a provisioned
// Core key into tablet.json or send it to the Miniserver.
func externalCoreKey() string {
	dir := os.Getenv("UC_TOKENS_HOME")
	if dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "core-api"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (c Config) minimal() Config {
	if c.RequireTLS || strings.HasPrefix(c.LocalURL, "https://") {
		c.AllowLegacyHTTP = false
	}
	if c.Token != "" {
		c.Password = ""
	}
	if c.CoreKey != "" && c.CoreKey == externalCoreKey() {
		c.CoreKey = ""
	}
	return c
}

func (d *dashboard) connection() M {
	d.RLock()
	s := d.link
	d.RUnlock()
	if s == nil || s.ws == nil {
		return nil
	}
	select {
	case <-s.done:
		return nil
	default:
	}
	// Check the actual WebSocket transport, independently of the setup URL.
	socket, secure := s.ws.UnderlyingConn().(*tls.Conn)
	protocol, security := "WS", "Disabled"
	if secure {
		protocol = "WSS"
		security = tls.VersionName(socket.ConnectionState().Version)
	}
	s.versionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.firmware, _ = (Config{LocalURL: s.serverURL, SerialNr: s.serial}).serverVersion(ctx)
	})
	select {
	case <-s.done:
		return nil
	default:
	}
	return M{"protocol": protocol, "tls": security, "firmware": s.firmware}
}
