package webmail

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RemoteImageMaxBytes bounds a single proxied image. It is deliberately small
// enough that a malicious mail cannot exhaust the 48 MiB API container.
const RemoteImageMaxBytes int64 = 8 << 20

const (
	remoteImageTimeout     = 10 * time.Second
	remoteImageMaxRedirect = 3
)

var (
	// ErrRemoteImageRejected marks client-caused failures: bad scheme/port,
	// private address, non-image MIME, oversized body, too many redirects.
	ErrRemoteImageRejected = errors.New("webmail: remote image rejected")
)

// RemoteImage is the fetched image plus its validated MIME type.
type RemoteImage struct {
	Data        []byte
	ContentType string
}

type remoteImageFetcher struct {
	resolve  func(context.Context, string) ([]net.IPAddr, error)
	dial     func(context.Context, string, string) (net.Conn, error)
	maxBytes int64
	timeout  time.Duration
}

func newRemoteImageFetcher() *remoteImageFetcher {
	return &remoteImageFetcher{
		resolve:  net.DefaultResolver.LookupIPAddr,
		dial:     (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		maxBytes: RemoteImageMaxBytes,
		timeout:  remoteImageTimeout,
	}
}

var defaultRemoteImageFetcher = newRemoteImageFetcher()

// FetchRemoteImage fetches an opted-in remote image through a fixed, validated
// public IP. It never forwards cookies or credentials.
func FetchRemoteImage(ctx context.Context, raw string) (*RemoteImage, error) {
	return defaultRemoteImageFetcher.fetch(ctx, raw)
}

func (f *remoteImageFetcher) fetch(ctx context.Context, raw string) (*RemoteImage, error) {
	ctx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()

	current := strings.TrimSpace(raw)
	for hop := 0; hop <= remoteImageMaxRedirect; hop++ {
		target, err := validateRemoteImageURL(current)
		if err != nil {
			return nil, err
		}
		addr, err := f.publicAddress(ctx, target.Hostname())
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, fmt.Errorf("%w: build request", ErrRemoteImageRejected)
		}
		// Keep the logical Host (and TLS SNI) but dial the IP we validated.
		req.Host = target.Host
		req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,image/bmp,image/x-icon")
		req.Header.Set("User-Agent", "HiveWebmailImageProxy/1.0")

		port := target.Port()
		if port == "" {
			if target.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		dialAddr := net.JoinHostPort(addr.String(), port)
		transport := &http.Transport{
			Proxy:             nil, // never let an env proxy bypass the IP check
			ForceAttemptHTTP2: false,
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return f.dial(ctx, "tcp", dialAddr)
			},
			TLSClientConfig: &tls.Config{
				ServerName: target.Hostname(),
				MinVersion: tls.VersionTLS12,
			},
		}
		client := &http.Client{
			Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
		resp, err := client.Do(req)
		transport.CloseIdleConnections()
		if err != nil {
			return nil, fmt.Errorf("%w: fetch failed", ErrRemoteImageRejected)
		}
		if resp.StatusCode >= http.StatusMultipleChoices && resp.StatusCode < http.StatusBadRequest {
			location := resp.Header.Get("Location")
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			if location == "" {
				return nil, fmt.Errorf("%w: redirect without location", ErrRemoteImageRejected)
			}
			next, parseErr := target.Parse(location)
			if parseErr != nil {
				return nil, fmt.Errorf("%w: invalid redirect", ErrRemoteImageRejected)
			}
			next.Scheme = strings.ToLower(next.Scheme)
			if next.Scheme != "http" && next.Scheme != "https" {
				return nil, fmt.Errorf("%w: invalid redirect scheme", ErrRemoteImageRejected)
			}
			if target.Scheme == "https" && next.Scheme == "http" {
				return nil, fmt.Errorf("%w: refusing https downgrade", ErrRemoteImageRejected)
			}
			current = next.String()
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("%w: upstream status %d", ErrRemoteImageRejected, resp.StatusCode)
		}
		contentType := resp.Header.Get("Content-Type")
		mediaType, _, parseErr := mime.ParseMediaType(contentType)
		if parseErr != nil || !allowedRemoteImageType(mediaType) {
			resp.Body.Close()
			return nil, fmt.Errorf("%w: unsupported content type", ErrRemoteImageRejected)
		}
		if resp.ContentLength > f.maxBytes {
			resp.Body.Close()
			return nil, fmt.Errorf("%w: image too large", ErrRemoteImageRejected)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("%w: read body", ErrRemoteImageRejected)
		}
		if int64(len(data)) > f.maxBytes {
			return nil, fmt.Errorf("%w: image too large", ErrRemoteImageRejected)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("%w: empty image", ErrRemoteImageRejected)
		}
		return &RemoteImage{Data: data, ContentType: mediaType}, nil
	}
	return nil, fmt.Errorf("%w: too many redirects", ErrRemoteImageRejected)
}

func validateRemoteImageURL(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > 2048 {
		return nil, fmt.Errorf("%w: url length", ErrRemoteImageRejected)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return nil, fmt.Errorf("%w: control character", ErrRemoteImageRejected)
		}
	}
	target, err := url.Parse(raw)
	if err != nil || !target.IsAbs() || target.Hostname() == "" {
		return nil, fmt.Errorf("%w: invalid url", ErrRemoteImageRejected)
	}
	target.Scheme = strings.ToLower(target.Scheme)
	if target.Scheme != "http" && target.Scheme != "https" {
		return nil, fmt.Errorf("%w: unsupported scheme", ErrRemoteImageRejected)
	}
	if target.User != nil {
		return nil, fmt.Errorf("%w: userinfo is not allowed", ErrRemoteImageRejected)
	}
	port := target.Port()
	if port == "" {
		if target.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if port != "80" && port != "443" {
		return nil, fmt.Errorf("%w: unsupported port", ErrRemoteImageRejected)
	}
	host := strings.ToLower(target.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || host == "metadata.google.internal" {
		return nil, fmt.Errorf("%w: internal host", ErrRemoteImageRejected)
	}
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return nil, fmt.Errorf("%w: private address", ErrRemoteImageRejected)
		}
	} else if !strings.Contains(host, ".") {
		return nil, fmt.Errorf("%w: single-label host", ErrRemoteImageRejected)
	}
	return target, nil
}

func (f *remoteImageFetcher) publicAddress(ctx context.Context, host string) (net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return nil, fmt.Errorf("%w: private address", ErrRemoteImageRejected)
		}
		return ip, nil
	}
	addrs, err := f.resolve(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, fmt.Errorf("%w: resolve host", ErrRemoteImageRejected)
	}
	var chosen net.IP
	for _, addr := range addrs {
		// Reject the whole host if any answer is private: a mixed-answer DNS
		// record is a classic rebinding signal.
		if !isPublicIP(addr.IP) {
			return nil, fmt.Errorf("%w: private address", ErrRemoteImageRejected)
		}
		if chosen == nil {
			chosen = addr.IP
		}
	}
	if chosen == nil {
		return nil, fmt.Errorf("%w: no public address", ErrRemoteImageRejected)
	}
	return chosen, nil
}

func allowedRemoteImageType(mediaType string) bool {
	switch strings.ToLower(mediaType) {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/avif",
		"image/bmp", "image/x-icon", "image/vnd.microsoft.icon":
		return true
	default:
		return false
	}
}

func isPublicIP(ip net.IP) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0, v4[0] == 10, v4[0] == 127, v4[0] >= 224:
			return false
		case v4[0] == 169 && v4[1] == 254:
			return false
		case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
			return false
		case v4[0] == 192 && v4[1] == 0 && (v4[2] == 0 || v4[2] == 2):
			return false
		case v4[0] == 198 && (v4[1] == 18 || v4[1] == 19):
			return false
		case v4[0] == 198 && v4[1] == 51 && v4[2] == 100:
			return false
		case v4[0] == 203 && v4[1] == 0 && v4[2] == 113:
			return false
		}
		return true
	}
	if len(ip) == net.IPv6len {
		// Documentation prefix; IsPrivate covers fc00::/7, IsLoopback covers ::1.
		if ip[0] == 0x20 && ip[1] == 0x01 && ip[2] == 0x0d && ip[3] == 0xb8 {
			return false
		}
	}
	return true
}
