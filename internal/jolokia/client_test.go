package jolokia

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return New(ts.URL+"/jolokia/", "u", "p", 2*time.Second)
}

func TestReadBulkAuthAndPerRequestErrors(t *testing.T) {
	var sent []map[string]any
	var user, pass, path string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ = r.BasicAuth()
		path = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&sent)
		_, _ = io.WriteString(w, `[{"status":200,"timestamp":1700000000,"value":{"A":1}},{"status":404,"error":"nope","value":null}]`)
	})
	res, err := c.Read(context.Background(), []Read{{MBean: "a:x=1", Attr: []string{"A"}}, {MBean: "b:x=1"}})
	if err != nil {
		t.Fatal(err)
	}
	if user != "u" || pass != "p" || path != "/jolokia/" || len(sent) != 2 || sent[0]["type"] != "read" || sent[1]["attribute"] != nil {
		t.Fatalf("user=%q path=%q sent=%v", user, path, sent)
	}
	if res[0].Err != nil || res[0].Timestamp.Unix() != 1700000000 || res[1].Err == nil || !strings.Contains(res[1].Err.Error(), "404") {
		t.Fatalf("%+v", res)
	}
}

func TestReadFailures(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"http 500":       func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", 500) },
		"not json":       func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html>") },
		"count mismatch": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "[]") },
		"too large": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `[{"status":200,"value":"`)
			_, _ = io.CopyN(w, zeros{}, maxResponse+10)
		},
	} {
		c := serve(t, h)
		if _, err := c.Read(context.Background(), []Read{{MBean: "a:x=1"}}); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

func TestReadHonoursContext(t *testing.T) {
	c := serve(t, func(http.ResponseWriter, *http.Request) { time.Sleep(time.Second) })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Read(ctx, []Read{{MBean: "a:x=1"}}); err == nil {
		t.Fatal("expected a timeout")
	}
}
