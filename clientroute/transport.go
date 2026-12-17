package clientroute

import (
	"bytes"
	"io"
	"net/http"
	"time"
)

// Result describes one completed primary request.
type Result struct {
	StartedAt time.Time
	Latency   time.Duration
	ServerNs  int64
	Status    int
	Err       error
}

func newHTTPTransport(maxConnsPerHost int) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = 2 * maxConnsPerHost
	transport.MaxIdleConnsPerHost = maxConnsPerHost
	transport.MaxConnsPerHost = maxConnsPerHost
	return transport
}

// Transport adapts Client to http.RoundTripper, so standard tooling (vegeta
// and any http.Client-based load driver) can drive route C through the
// client-side mirroring library.
type Transport struct {
	Client *Client
	// OnResult optionally receives the outcome of every primary request.
	OnResult func(Result)
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	status, _, serverNs, body, err := t.Client.DoResponse(req.Context(), req.URL.RequestURI())
	lat := time.Since(start)
	if t.OnResult != nil {
		t.OnResult(Result{StartedAt: start, Latency: lat, ServerNs: serverNs, Status: status, Err: err})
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
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
		Header:        make(http.Header),
	}, nil
}
