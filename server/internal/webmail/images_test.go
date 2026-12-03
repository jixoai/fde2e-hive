package webmail

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testFetcher(t *testing.T, server *httptest.Server) *remoteImageFetcher {
	t.Helper()
	return &remoteImageFetcher{
		resolve: func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		},
		dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "tcp", server.Listener.Addr().String())
		},
		maxBytes: 1 << 20,
		timeout:  2 * time.Second,
	}
}

func TestValidateRemoteImageURL(t *testing.T) {
	valid := []string{
		"http://images.example.test/a.png",
		"https://cdn.example.com:443/a.jpg",
		"http://93.184.216.34/x.gif",
	}
	for _, raw := range valid {
		if _, err := validateRemoteImageURL(raw); err != nil {
			t.Errorf("valid URL rejected: %s: %v", raw, err)
		}
	}
	invalid := []string{
		"ftp://example.com/a.png",
		"http://user:pass@example.com/a.png",
		"http://example.com:8080/a.png",
		"http://localhost/a.png",
		"http://foo.local/a.png",
		"http://intranet/a.png",
		"http://127.0.0.1/a.png",
		"http://[::1]/a.png",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/a.png",
		"http://192.168.1.1/a.png",
		"javascript:alert(1)",
		"",
	}
	for _, raw := range invalid {
		if _, err := validateRemoteImageURL(raw); err == nil {
			t.Errorf("invalid URL accepted: %q", raw)
		}
	}
}

func TestIsPublicIP(t *testing.T) {
	for _, raw := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "198.18.0.1", "192.0.2.1", "::1", "fc00::1", "fe80::1", "2001:db8::1"} {
		if isPublicIP(net.ParseIP(raw)) {
			t.Errorf("%s accepted as public", raw)
		}
	}
	for _, raw := range []string{"93.184.216.34", "1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !isPublicIP(net.ParseIP(raw)) {
			t.Errorf("%s rejected as private", raw)
		}
	}
}

func TestFetchRemoteImage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("proxy forwarded credentials")
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png-bytes"))
	}))
	defer server.Close()
	image, err := testFetcher(t, server).fetch(context.Background(), "http://images.example.test/a.png")
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if string(image.Data) != "png-bytes" || image.ContentType != "image/png" {
		t.Errorf("image = %+v", image)
	}
}

func TestFetchRemoteImageRejectsPrivateResolution(t *testing.T) {
	f := &remoteImageFetcher{
		resolve: func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.1")}}, nil
		},
		dial: func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("dial must not be called for a private address")
			return nil, nil
		},
		maxBytes: 1 << 20,
		timeout:  time.Second,
	}
	_, err := f.fetch(context.Background(), "http://images.example.test/a.png")
	if !errors.Is(err, ErrRemoteImageRejected) {
		t.Fatalf("err = %v, want ErrRemoteImageRejected", err)
	}
}

func TestFetchRemoteImageRejectsRedirectToPrivate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/secret.png", http.StatusFound)
	}))
	defer server.Close()
	_, err := testFetcher(t, server).fetch(context.Background(), "http://images.example.test/a.png")
	if !errors.Is(err, ErrRemoteImageRejected) {
		t.Fatalf("err = %v, want ErrRemoteImageRejected", err)
	}
}

func TestFetchRemoteImageRejectsNonImage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>"))
	}))
	defer server.Close()
	_, err := testFetcher(t, server).fetch(context.Background(), "http://images.example.test/a.png")
	if !errors.Is(err, ErrRemoteImageRejected) {
		t.Fatalf("err = %v, want ErrRemoteImageRejected", err)
	}
}

func TestFetchRemoteImageRejectsOversize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte(strings.Repeat("x", 2048)))
	}))
	defer server.Close()
	f := testFetcher(t, server)
	f.maxBytes = 1024
	_, err := f.fetch(context.Background(), "http://images.example.test/a.png")
	if !errors.Is(err, ErrRemoteImageRejected) {
		t.Fatalf("err = %v, want ErrRemoteImageRejected", err)
	}
}

func TestSanitizeHTMLRemoteImagesUseProxy(t *testing.T) {
	result := SanitizeHTML(`<img src="https://cdn.example.com/a.png">`, nil, SanitizeOptions{
		AllowRemoteImages: true,
		RemoteImageProxy: func(raw string) (string, bool) {
			return "/api/mail/webmail/images?url=" + raw, true
		},
	})
	if !strings.Contains(result.HTML, `src="/api/mail/webmail/images?url=https://cdn.example.com/a.png"`) {
		t.Errorf("remote image was not proxied: %s", result.HTML)
	}
	if result.BlockedImages != 0 {
		t.Errorf("BlockedImages = %d, want 0", result.BlockedImages)
	}
}
