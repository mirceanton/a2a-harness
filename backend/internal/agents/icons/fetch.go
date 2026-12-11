package icons

import (
	"context"
	"encoding/base64"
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

// maxIconBytes caps fetched and embedded icons.
const maxIconBytes = 256 << 10 // 256 KB

// iconContentTypes is the allowlist of servable image types.
var iconContentTypes = map[string]bool{
	"image/png":     true,
	"image/jpeg":    true,
	"image/svg+xml": true,
	"image/webp":    true,
	"image/gif":     true,
}

// extraBlockedNets are non-public ranges net.IP's helpers do not name:
// CGNAT, documentation/benchmarking space and reserved IPv4.
var extraBlockedNets = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4"} {
		_, n, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(err)
		}
		nets = append(nets, n)
	}
	return nets
}()

// isPublicIP reports whether an address is safe to dial for an icon fetch:
// no loopback, private (RFC1918 / fc00::/7), link-local, multicast,
// unspecified or other reserved space.
func isPublicIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, n := range extraBlockedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

type resolveFunc func(ctx context.Context, host string) ([]net.IP, error)

func defaultResolve(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, a := range addrs {
		ips = append(ips, a.IP)
	}
	return ips, nil
}

// fetcher fetches remote icons with SSRF guards. The hostname is resolved
// once, every resolved address is checked, and the connection dials the
// checked address directly — no second resolution, so DNS cannot rebind
// between check and dial. Redirects are re-checked the same way (same
// transport) and may never leave https.
type fetcher struct {
	client *http.Client
}

func newFetcher(resolve resolveFunc, allow func(net.IP) bool, timeout time.Duration) *fetcher {
	dialer := &net.Dialer{Timeout: timeout}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := resolve(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("resolve %s: no addresses", host)
			}
			for _, ip := range ips {
				if !allow(ip) {
					return nil, fmt.Errorf("refusing to dial %s (%s): address is not public", host, ip)
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
	return &fetcher{client: &http.Client{
		Transport: transport,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect to non-https URL %q", req.URL.Redacted())
			}
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}}
}

// fetch downloads one https icon. Any failure is returned to the caller,
// which falls back to initials — a down icon host never breaks the icon.
func (f *fetcher) fetch(ctx context.Context, rawURL string) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", fmt.Errorf("icon URL: %w", err)
	}
	if u.Scheme != "https" {
		return nil, "", fmt.Errorf("icon URL scheme %q not allowed (https only)", u.Scheme)
	}
	if u.Host == "" || u.User != nil {
		return nil, "", errors.New("icon URL must be a plain https host")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("icon fetch: status %d", resp.StatusCode)
	}
	rawCT := resp.Header.Get("Content-Type")
	ct, _, err := mime.ParseMediaType(rawCT)
	if rawCT == "" || err != nil || !iconContentTypes[ct] {
		return nil, "", fmt.Errorf("icon fetch: content type %q not allowed", rawCT)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxIconBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxIconBytes {
		return nil, "", errors.New("icon exceeds the 256 KB size cap")
	}
	return data, ct, nil
}

// decodeDataURL decodes data:image/... URLs (annotation icons only). The
// mediatype must be on the image allowlist and the decoded bytes under the
// size cap; both base64 and percent-encoded payloads are accepted.
func decodeDataURL(raw string) ([]byte, string, error) {
	if !strings.HasPrefix(raw, "data:") {
		return nil, "", errors.New("not a data URL")
	}
	if len(raw) > 4*maxIconBytes {
		return nil, "", errors.New("data URL exceeds the 256 KB size cap")
	}
	rest := raw[len("data:"):]
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return nil, "", errors.New("malformed data URL")
	}
	meta, payload := rest[:comma], rest[comma+1:]
	isBase64 := strings.HasSuffix(meta, ";base64")
	mediatype := strings.TrimSuffix(meta, ";base64")
	ct, _, err := mime.ParseMediaType(mediatype)
	if err != nil || !iconContentTypes[ct] {
		return nil, "", fmt.Errorf("data URL mediatype %q not allowed", mediatype)
	}
	var data []byte
	if isBase64 {
		data, err = io.ReadAll(io.LimitReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload)), maxIconBytes+1))
	} else {
		var unescaped string
		unescaped, err = url.PathUnescape(payload)
		if err == nil {
			data = []byte(unescaped)
		}
	}
	if err != nil {
		return nil, "", fmt.Errorf("data URL payload: %w", err)
	}
	if len(data) > maxIconBytes {
		return nil, "", errors.New("data URL exceeds the 256 KB size cap")
	}
	return data, ct, nil
}

// validRemoteURL accepts plain https URLs (no credentials in the URL).
func validRemoteURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}
