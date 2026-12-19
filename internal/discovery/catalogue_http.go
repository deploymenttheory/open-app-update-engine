package discovery

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"
)

func catalogueDial(_ context.Context, _, addr string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(addr)
	ip := peer.Addr().Unmap()
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
		return errDestination
	}
	return nil
}

func readRemote(req *http.Request, limit int) ([]byte, error) {
	if limit <= 0 || limit > 8<<20 {
		return nil, errBudget
	}
	dial := net.Dialer{ControlContext: catalogueDial, Timeout: 10 * time.Second}
	rt := &http.Transport{
		DialContext:            dial.DialContext,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32768,
	}
	ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
	defer cancel()
	res, err := rt.RoundTrip(req.Clone(ctx))
	if err != nil {
		return nil, errRecording
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > int64(limit) {
		return nil, errRecording
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
	if err != nil || len(body) > limit ||
		res.ContentLength >= 0 && int64(len(body)) != res.ContentLength {
		return nil, errRecording
	}
	return body, nil
}
