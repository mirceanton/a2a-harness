package icons

import (
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// iconServer is an httptest TLS icon host. The fetcher under test resolves
// example.com (covered by the httptest certificate) to the server's loopback
// address; the IP allowlist is relaxed to exactly that address so the fetch
// mechanics can be exercised. The real guard (isPublicIP) is tested separately
// below — it rejects loopback, so production fetches never reach such a host.
type iconServer struct {
	srv  *httptest.Server
	port string
	f    *fetcher
}

func newIconServer(t *testing.T, handler http.HandlerFunc, timeout time.Duration) *iconServer {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	serverIP := net.ParseIP(u.Hostname())
	is := &iconServer{srv: srv, port: u.Port()}
	is.f = newFetcher(func(_ context.Context, host string) ([]net.IP, error) {
		if host == "example.com" {
			return []net.IP{serverIP}, nil
		}
		if host == "private.example.test" {
			return []net.IP{net.ParseIP("10.99.99.99")}, nil
		}
		return nil, fmt.Errorf("unexpected host %q", host)
	}, func(ip net.IP) bool { return ip.Equal(serverIP) }, timeout)
	is.f.client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	return is
}

func (is *iconServer) url(path string) string {
	return "https://example.com:" + is.port + path
}

var pngBytes = []byte("\x89PNG\r\n\x1a\nfake-png-body")

func pngHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(pngBytes)
}

func TestFetchHTTPSIcon(t *testing.T) {
	is := newIconServer(t, pngHandler, 2*time.Second)
	data, ct, err := is.f.fetch(context.Background(), is.url("/icon.png"))
	if err != nil || ct != "image/png" || string(data) != string(pngBytes) {
		t.Fatalf("fetch = %q %q %v", data, ct, err)
	}
}

func TestFetchRejectsHTTPScheme(t *testing.T) {
	f := newFetcher(defaultResolve, isPublicIP, time.Second)
	_, _, err := f.fetch(context.Background(), "http://example.com/icon.png")
	if err == nil || !strings.Contains(err.Error(), "https only") {
		t.Fatalf("http must be rejected before any dial: %v", err)
	}
}

// TestFetchRejectsPrivateResolution is the DNS-rebinding guard: a public-looking
// hostname whose resolution lands on a private/loopback address is refused at
// dial time, with the real isPublicIP check.
func TestFetchRejectsPrivateResolution(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1", "100.64.0.1", "0.0.0.0", "fc00::1", "fe80::1"} {
		t.Run(ip, func(t *testing.T) {
			f := newFetcher(func(context.Context, string) ([]net.IP, error) {
				return []net.IP{net.ParseIP(ip)}, nil
			}, isPublicIP, time.Second)
			_, _, err := f.fetch(context.Background(), "https://icons.example.com/icon.png")
			if err == nil || !strings.Contains(err.Error(), "not public") {
				t.Fatalf("resolution to %s must be refused: %v", ip, err)
			}
		})
	}
}

func TestIsPublicIP(t *testing.T) {
	blocked := []string{"127.0.0.1", "::1", "10.1.2.3", "192.168.0.1", "172.16.5.5", "169.254.10.10",
		"100.64.1.1", "192.0.0.1", "198.18.0.1", "240.0.0.1", "255.255.255.255", "0.0.0.0", "::",
		"fc00::1", "fe80::1", "ff02::1", "224.0.0.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1"}
	for _, s := range blocked {
		if isPublicIP(net.ParseIP(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}
	for _, s := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946", "8.8.8.8"} {
		if !isPublicIP(net.ParseIP(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
	if isPublicIP(nil) {
		t.Error("nil must be blocked")
	}
}

func TestFetchRejectsRedirectToPrivateAddress(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://private.example.test/icon.png", http.StatusFound)
	}, 2*time.Second)
	_, _, err := is.f.fetch(context.Background(), is.url("/icon.png"))
	if err == nil || !strings.Contains(err.Error(), "not public") {
		t.Fatalf("redirect resolved to a private address must be refused: %v", err)
	}
}

func TestFetchRejectsRedirectToHTTP(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/icon.png", http.StatusFound)
	}, 2*time.Second)
	_, _, err := is.f.fetch(context.Background(), is.url("/icon.png"))
	if err == nil || !strings.Contains(err.Error(), "non-https") {
		t.Fatalf("redirect to http must be refused: %v", err)
	}
}

func TestFetchFollowsSafeRedirect(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved.png" {
			http.Redirect(w, r, "https://"+r.Host+"/icon.png", http.StatusFound)
			return
		}
		pngHandler(w, r)
	}, 2*time.Second)
	data, ct, err := is.f.fetch(context.Background(), is.url("/moved.png"))
	if err != nil || ct != "image/png" || string(data) != string(pngBytes) {
		t.Fatalf("safe https redirect must be followed: %q %q %v", data, ct, err)
	}
}

func TestFetchRejectsOversize(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, maxIconBytes+1))
	}, 2*time.Second)
	_, _, err := is.f.fetch(context.Background(), is.url("/big.png"))
	if err == nil || !strings.Contains(err.Error(), "size cap") {
		t.Fatalf("oversize icon must be rejected: %v", err)
	}
}

func TestFetchRejectsWrongContentType(t *testing.T) {
	for _, ct := range []string{"text/html", "application/octet-stream", "", "image/tiff"} {
		t.Run(ct, func(t *testing.T) {
			is := newIconServer(t, func(w http.ResponseWriter, _ *http.Request) {
				// Set even the empty case explicitly: an unset header would be
				// sniffed to image/png by the server before it reaches us.
				w.Header().Set("Content-Type", ct)
				_, _ = w.Write(pngBytes)
			}, 2*time.Second)
			_, _, err := is.f.fetch(context.Background(), is.url("/icon"))
			if err == nil || !strings.Contains(err.Error(), "content type") {
				t.Fatalf("content type %q must be rejected: %v", ct, err)
			}
		})
	}
}

func TestFetchRejectsNonOKStatus(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "gone", http.StatusNotFound)
	}, 2*time.Second)
	if _, _, err := is.f.fetch(context.Background(), is.url("/icon.png")); err == nil {
		t.Fatal("404 must be an error")
	}
}

func TestFetchTimeout(t *testing.T) {
	is := newIconServer(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		pngHandler(w, nil)
	}, 50*time.Millisecond)
	if _, _, err := is.f.fetch(context.Background(), is.url("/slow.png")); err == nil {
		t.Fatal("a slow host must time out")
	}
}

func TestFetchRejectsUserinfoURL(t *testing.T) {
	f := newFetcher(defaultResolve, isPublicIP, time.Second)
	if _, _, err := f.fetch(context.Background(), "https://user:pass@example.com/icon.png"); err == nil {
		t.Fatal("credentials in the icon URL must be rejected")
	}
}

func TestDataDataURL(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	data, ct, err := decodeDataURL("data:image/png;base64," + b64)
	if err != nil || ct != "image/png" || string(data) != string(pngBytes) {
		t.Fatalf("base64 data URL = %q %q %v", data, ct, err)
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg"/>`
	data, ct, err = decodeDataURL("data:image/svg+xml," + url.PathEscape(svg))
	if err != nil || ct != "image/svg+xml" || string(data) != svg {
		t.Fatalf("percent-encoded data URL = %q %q %v", data, ct, err)
	}
}

func TestDataDataURLRejections(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	cases := []string{
		"data:text/html;base64," + b64,                          // wrong mediatype
		"data:image/png;base64,!!!not-base64!!!",                // corrupt payload
		"data:image/png," + strings.Repeat("A", 3*maxIconBytes), // oversize payload
		"data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, maxIconBytes+1)),
		"https://example.com/icon.png", // not a data URL
		"data:image/png",               // no payload separator
	}
	for _, raw := range cases {
		if _, _, err := decodeDataURL(raw); err == nil {
			t.Errorf("must be rejected: %.60q", raw)
		}
	}
}
