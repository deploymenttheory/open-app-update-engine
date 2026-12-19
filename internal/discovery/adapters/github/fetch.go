package github

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var releaseURL = regexp.MustCompile(
	`^https://api\.github\.com/repos/PowerShell/PowerShell/releases\?(per_page=30&page=[1-9][0-9]*|page=[1-9][0-9]*&per_page=30)$`,
)

func dialPublic(_ context.Context, _, address string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(address)
	ip := peer.Addr().Unmap()
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		return errRelease
	}
	return nil
}

func Transport() *http.Transport {
	dial := net.Dialer{ControlContext: dialPublic, Timeout: 10 * time.Second}
	return &http.Transport{
		DialContext:            dial.DialContext,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32768,
	}
}

func Fetch(
	ctx context.Context,
	transport http.RoundTripper,
	address string,
	limit int,
) ([]byte, string, error) {
	if !releaseURL.MatchString(address) || limit <= 0 || limit > 8<<20 {
		return nil, "", errRelease
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, "", errRelease
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := transport.RoundTrip(req)
	if err != nil {
		return nil, "", errRelease
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > int64(limit) ||
		res.Header.Get("Content-Range") != "" {
		return nil, "", errRelease
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil || len(data) > limit ||
		res.ContentLength >= 0 && int64(len(data)) != res.ContentLength {
		return nil, "", errRelease
	}
	next := ""
	for _, link := range res.Header.Values("Link") {
		for part := range strings.SplitSeq(link, ",") {
			uri, rel, ok := strings.Cut(strings.TrimSpace(part), ";")
			if !ok {
				return nil, "", errRelease
			}
			if strings.TrimSpace(rel) != `rel="next"` {
				continue
			}
			if next != "" {
				return nil, "", errRelease
			}
			next = strings.Trim(uri, "<>")
			if !releaseURL.MatchString(next) {
				return nil, "", errRelease
			}
		}
	}
	return data, next, nil
}
