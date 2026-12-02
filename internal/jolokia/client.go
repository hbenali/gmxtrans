// Package jolokia is a minimal Jolokia (JMX over HTTP/JSON) read client.
package jolokia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxResponse bounds what one poll may allocate if the endpoint misbehaves.
const maxResponse = 32 << 20

// Client talks to one Jolokia endpoint.
type Client struct {
	url, user, pass string
	http            *http.Client
}

// New returns a client for url (e.g. http://host:8778/jolokia).
func New(url, user, pass string, timeout time.Duration) *Client {
	return &Client{
		url: strings.TrimRight(url, "/"), user: user, pass: pass,
		http: &http.Client{Timeout: timeout},
	}
}

// Read is one "read" operation.
type Read struct {
	MBean string   `json:"mbean"`
	Attr  []string `json:"attribute,omitempty"`
}

// Result is the outcome of one Read. Err is set when Jolokia reported an
// error for this request only (e.g. the MBean does not exist).
type Result struct {
	Value     any
	Timestamp time.Time
	Err       error
}

type wireRequest struct {
	Type  string   `json:"type"`
	MBean string   `json:"mbean"`
	Attr  []string `json:"attribute,omitempty"`
}

type wireResponse struct {
	Value     json.RawMessage `json:"value"`
	Status    int             `json:"status"`
	Error     string          `json:"error"`
	Timestamp int64           `json:"timestamp"`
}

// Read runs all reads in one bulk POST and returns one Result per Read, in order.
func (c *Client) Read(ctx context.Context, reads []Read) ([]Result, error) {
	reqs := make([]wireRequest, len(reads))
	for i, r := range reads {
		reqs[i] = wireRequest{Type: "read", MBean: r.MBean, Attr: r.Attr}
	}
	body, err := json.Marshal(reqs)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.user != "" {
		req.SetBasicAuth(c.user, c.pass)
	}
	resp, err := c.http.Do(req) // #nosec G704 -- the URL is the operator's own configuration
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jolokia: HTTP %s", resp.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxResponse {
		return nil, fmt.Errorf("jolokia: response larger than %d bytes", maxResponse)
	}
	var wire []wireResponse
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, fmt.Errorf("jolokia: decoding response: %w", err)
	}
	if len(wire) != len(reads) {
		return nil, fmt.Errorf("jolokia: got %d responses for %d requests", len(wire), len(reads))
	}
	out := make([]Result, len(wire))
	for i, w := range wire {
		if w.Status != http.StatusOK {
			out[i].Err = fmt.Errorf("jolokia: %s: status %d: %s", reads[i].MBean, w.Status, w.Error)
			continue
		}
		if err := json.Unmarshal(w.Value, &out[i].Value); err != nil {
			out[i].Err = fmt.Errorf("jolokia: %s: %w", reads[i].MBean, err)
			continue
		}
		if w.Timestamp > 0 {
			out[i].Timestamp = time.Unix(w.Timestamp, 0)
		}
	}
	return out, nil
}
