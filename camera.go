package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/icholy/digest"
)

type cameraInfo struct{ StreamURL, User, Pass string }

// Request video credentials only over the authenticated, fully encrypted session.
// Keep them out of the web view, catalog, logs and saved configuration.
func (s *session) camera(ctx context.Context, e Entity) (cameraInfo, bool) {
	if s.cameraBlock == nil || !validID.MatchString(e.uuid) {
		return cameraInfo{}, false
	}
	raw := []byte(fmt.Sprintf("salt/%x/jdev/sps/io/%s/securedDetails", s.cameraSalt, e.uuid))
	raw = append(raw, make([]byte, aes.BlockSize-len(raw)%aes.BlockSize)...)
	cipher.NewCBCEncrypter(s.cameraBlock, s.cameraIV).CryptBlocks(raw, raw)
	reply := s.panelRequest(ctx, "jdev/sys/fenc/"+url.QueryEscape(base64.StdEncoding.EncodeToString(raw)))
	data, err := decodeHTTPReply(200, reply, s.cameraBlock, s.cameraIV)
	var details struct{ VideoInfo cameraInfo }
	if err != nil || decodeObject(data, &details) != nil {
		return cameraInfo{}, false
	}
	info := details.VideoInfo
	u, err := url.Parse(info.StreamURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || strings.EqualFold(u.Hostname(), "remoteConnect") {
		return cameraInfo{}, false
	}
	if strings.EqualFold(u.Hostname(), "cloudDNS") {
		server, err := url.Parse(s.serverURL)
		if err != nil || server.Hostname() == "" {
			return cameraInfo{}, false
		}
		port := u.Port()
		u.Host = server.Hostname()
		if port != "" {
			u.Host = net.JoinHostPort(server.Hostname(), port)
		} else if strings.Contains(u.Host, ":") {
			u.Host = "[" + u.Host + "]"
		}
	}
	info.StreamURL = u.String()
	return info, true
}

const maxCameraFrame = 2 << 20

type cameraFailure string

func (e cameraFailure) Error() string { return string(e) }

// Some door stations omit MIME boundaries or send a different boundary
// than the one in Content-Type. Read complete JPEGs without waiting for
// the following frame. Skip embedded EXIF thumbnails before the scan.
func splitJPEG(data []byte, atEOF bool) (int, []byte, error) {
	start := bytes.Index(data, []byte{0xff, 0xd8, 0xff})
	if start < 0 {
		if len(data) > 65536 {
			return 0, nil, protocol
		}
		return 0, nil, nil
	}
	pos := start + 2
	for pos+4 <= len(data) {
		if data[pos] != 0xff || data[pos+1] == 0xda {
			break
		}
		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		if size < 2 {
			break
		}
		pos += size + 2
	}
	if pos < len(data) {
		if end := bytes.Index(data[pos:], []byte{0xff, 0xd9}); end >= 0 {
			end += pos + 2
			return end, data[start:end], nil
		}
	}
	return 0, nil, nil
}

func cameraFrames(ctx context.Context, info cameraInfo, emit func([]byte) error) error {
	req, err := http.NewRequestWithContext(ctx, "GET", info.StreamURL, nil)
	if err != nil {
		return cameraFailure("Invalid camera URL")
	}
	user, pass := info.User, info.Pass
	if req.URL.User != nil {
		if user == "" {
			user = req.URL.User.Username()
			pass, _ = req.URL.User.Password()
		}
		req.URL.User = nil
	}
	req.Header.Set("Accept", "multipart/x-mixed-replace, image/jpeg, */*")
	client := http.Client{Transport: localHTTP.Transport, CheckRedirect: localHTTP.CheckRedirect}
	res, err := client.Do(req)
	if err == nil && res.StatusCode == 401 && user != "" {
		chal, challengeErr := digest.FindChallenge(res.Header)
		res.Body.Close()
		if challengeErr == nil {
			cred, err := digest.Digest(chal, digest.Options{Method: req.Method, URI: req.URL.RequestURI(), Username: user, Password: pass})
			if err != nil {
				return cameraFailure("Unsupported Digest challenge")
			}
			req.Header.Set("Authorization", cred.String())
		} else if strings.Contains(strings.ToLower(res.Header.Get("WWW-Authenticate")), "basic") {
			req.SetBasicAuth(user, pass)
		} else {
			return cameraFailure("Unsupported camera authentication")
		}
		res, err = client.Do(req)
	}
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return cameraFailure("Camera certificate not trusted")
		}
		return cameraFailure("Camera unreachable on LAN")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		if res.StatusCode == 401 || res.StatusCode == 403 {
			return cameraFailure("Camera access denied · check credentials")
		}
		return cameraFailure(fmt.Sprintf("Camera HTTP %d · check stream URL", res.StatusCode))
	}
	typ := strings.ToLower(res.Header.Get("Content-Type"))
	if strings.Contains(typ, "text/html") {
		return cameraFailure("Camera returned HTML · use the MJPEG URL")
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64<<10), maxCameraFrame)
	scanner.Split(splitJPEG)
	var next time.Time
	for scanner.Scan() {
		if time.Now().Before(next) {
			continue
		}
		if err := emit(scanner.Bytes()); err != nil {
			return err
		}
		next = time.Now().Add(250 * time.Millisecond)
	}
	if next.IsZero() {
		return cameraFailure("No readable JPEG frames")
	}
	if strings.HasPrefix(typ, "multipart/") {
		return io.EOF
	}
	if scanner.Err() != nil {
		return offline
	}
	return nil
}

func (s *session) liveCamera(w http.ResponseWriter, r *http.Request, e Entity) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	go func() {
		select {
		case <-s.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	info, ok := s.camera(ctx, e)
	if !ok {
		w.WriteHeader(404)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	sent := false
	emit := func(frame []byte) error {
		sent = true
		if err := binary.Write(w, binary.BigEndian, uint32(len(frame))); err != nil {
			return err
		}
		if _, err := w.Write(frame); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	}
	for ctx.Err() == nil {
		if err := cameraFrames(ctx, info, emit); err != nil {
			if reason, ok := err.(cameraFailure); ok && !sent {
				http.Error(w, string(reason), 502)
				return
			}
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
	if !sent {
		w.WriteHeader(502)
	}
}
