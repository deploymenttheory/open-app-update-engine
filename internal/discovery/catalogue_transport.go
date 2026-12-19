package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"syscall"
	"time"
)

// Keep the SDK on the requested resource and reject all implicit redirects.
type catalogueTransport struct {
	r                    *Replay
	source, address, ref string
	left                 limits
}

func (t *catalogueTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	addr := req.URL.String()
	u, err := safeURL(addr)
	if err != nil || req.Method != "GET" || addr != t.address ||
		!slices.Contains(t.r.profile.Origins[t.source], "https://"+u.Host) {
		return nil, errDestination
	}
	if t.left.Fetches <= 0 {
		return nil, errBudget
	}
	t.left.Fetches--
	var raw []byte
	status := 200
	if t.r.liveSource == t.source {
		raw, err = readRemote(req, t.left.Bytes)
		if err != nil {
			return nil, err
		}
	} else {
		var recorded struct {
			Body   json.RawMessage `json:"body"`
			Status int             `json:"status"`
		}
		data := t.r.fixture.Pages[addr]
		if len(data) > t.left.Bytes || json.Unmarshal(data, &recorded) != nil {
			return nil, errRecording
		}
		if recorded.Status != 0 {
			status = recorded.Status
		}
		raw = recorded.Body
	}
	if status == 200 && !jsontext.Value(raw).IsValid() {
		return nil, errRecording
	}
	t.left.Bytes -= len(raw)
	t.ref = reference(raw)
	return &http.Response{
		Request:       req,
		StatusCode:    status,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(bytes.NewReader(raw)),
		ContentLength: int64(len(raw)),
	}, nil
}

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
