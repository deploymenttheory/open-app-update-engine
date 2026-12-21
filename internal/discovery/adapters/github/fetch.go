package github

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// GitHub uses the immutable numeric repository ID in Link headers even
// when the initial request uses the owner and name.
var releaseURL = regexp.MustCompile(
	`^https://api[.]github[.]com/(?:repos/PowerShell/PowerShell|repositories/49609581)/releases[?]` +
		`(?:per_page=30&page=([1-9][0-9]*)|page=([1-9][0-9]*)&per_page=30)$`,
)

func pageNumber(address string) int {
	parts := releaseURL.FindStringSubmatch(address)
	if parts == nil {
		return 0
	}
	// Exactly one capture contains the page number, depending on query order.
	n, err := strconv.ParseInt(parts[1]+parts[2], 10, 31)
	if err != nil {
		return 0
	}
	return int(n)
}

// ValidNext applies the same repository and ordering checks to recorded pages.
func ValidNext(current, next string) bool {
	n := pageNumber(current)
	return n > 0 && (next == "" || pageNumber(next) == n+1)
}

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
	if pageNumber(address) == 0 || limit <= 0 || limit > 8<<20 {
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
	next, err := continuation(address, res.Header.Values("Link"))
	if err != nil {
		return nil, "", err
	}
	return data, next, nil
}

// Reject unsupported Link syntax instead of treating it as the last page.
func continuation(address string, links []string) (string, error) {
	next := ""
	for _, link := range links {
		for part := range strings.SplitSeq(link, ",") {
			uri, rel, ok := strings.Cut(strings.TrimSpace(part), ";")
			if !ok || len(uri) < 3 || uri[0] != '<' || uri[len(uri)-1] != '>' {
				return "", errRelease
			}
			switch strings.TrimSpace(rel) {
			case `rel="prev"`, `rel="first"`, `rel="last"`, "rel=prev", "rel=first", "rel=last":
				continue
			case `rel="next"`, "rel=next":
				if next != "" {
					return "", errRelease
				}
				next = uri[1 : len(uri)-1]
				if !ValidNext(address, next) {
					return "", errRelease
				}
			default:
				return "", errRelease
			}
		}
	}
	return next, nil
}
