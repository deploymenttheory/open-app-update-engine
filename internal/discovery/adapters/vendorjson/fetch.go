// Package vendorjson reads one bounded JSON response from an approved origin.
package vendorjson

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

var errFeed = errors.New("incomplete or unapproved vendor JSON response")

// Check the actual resolved destination for each connection, including
// secondary addresses. The transport has no proxy or cookie jar.
func public(_ context.Context, _, address string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(address)
	ip := peer.Addr().Unmap()
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() ||
		ip.IsLinkLocalUnicast() {
		return errFeed
	}
	for _, block := range []string{"100.64.0.0/10", "198.18.0.0/15", "192.0.0.0/24", "64:ff9b::/96", "2001::/32", "2002::/16"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return errFeed
		}
	}
	return nil
}

func Transport() *http.Transport {
	dial := net.Dialer{ControlContext: public, Timeout: 10 * time.Second}
	return &http.Transport{
		DialContext:            dial.DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		ResponseHeaderTimeout:  10 * time.Second,
		MaxResponseHeaderBytes: 32768,
		DisableKeepAlives:      true,
	}
}

// Fetch performs one request. A redirect is a failed feed. No response
// headers, URL-bearing transport errors or partial bytes escape this call.
func Fetch(ctx context.Context, rt http.RoundTripper, address string, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil || req.URL.Scheme != "https" || req.URL.User != nil || limit <= 0 ||
		limit > 8<<20 {
		return nil, errFeed
	}
	req.Header.Set("Accept", "application/json")
	res, err := rt.RoundTrip(req)
	if err != nil {
		return nil, errFeed
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > int64(limit) ||
		res.Header.Get("Content-Range") != "" {
		return nil, errFeed
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil || len(body) > limit ||
		(res.ContentLength >= 0 && int64(len(body)) != res.ContentLength) ||
		!jsontext.Value(body).IsValid() {
		return nil, errFeed
	}
	return body, nil
}
