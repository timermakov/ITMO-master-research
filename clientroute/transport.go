package clientroute

import (
	"bytes"
	"io"
	"net/http"
	"time"
)

// Transport adapts Client to http.RoundTripper, so standard tooling (vegeta
// and any http.Client-based load driver) can drive route C through the
// client-side mirroring library.
type Transport struct {
	Client *Client
	// OnResult optionally receives latency, server-side workload duration and
	// outcome for every primary request.
	OnResult func(latency time.Duration, serverNs int64, ok bool)
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	status, _, serverNs, err := t.Client.DoDetail(req.Context(), req.URL.RequestURI())
	lat := time.Since(start)
	if t.OnResult != nil {
		t.OnResult(lat, serverNs, err == nil && status == http.StatusOK)
	}
	if err != nil {
		return nil, err
	}
	return &http.Response{
		Status:        http.StatusText(status),
		StatusCode:    status,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Body:          io.NopCloser(bytes.NewReader(nil)),
		ContentLength: 0,
		Request:       req,
		Header:        make(http.Header),
	}, nil
}
