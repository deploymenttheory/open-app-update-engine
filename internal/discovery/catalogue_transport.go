package discovery

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
	"net/http"
	"slices"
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
