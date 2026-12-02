package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/jolokia"
	"github.com/hbenali/gmxtrans/internal/metric"
	"github.com/hbenali/gmxtrans/internal/output"
)

func jolokiaStub(t *testing.T, user string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _, _ := r.BasicAuth(); u != user {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `[{"status":200,"timestamp":1700000000,"value":{"HeapMemoryUsage":{"used":42,"max":100}}},
		 {"status":404,"error":"javax.management.InstanceNotFoundException","value":null}]`)
	}))
}

func cfg(t *testing.T, url string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(`{"servers":[{"name":"s","url":"` + url + `","username":"u","password":"p",
	 "queries":[{"obj":"java.lang:type=Memory","attr":["HeapMemoryUsage"]},{"obj":"x:type=Missing"}]}],
	 "outputs":[{"type":"stdout"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestOnceEndToEnd(t *testing.T) {
	ts := jolokiaStub(t, "u")
	defer ts.Close()
	var out bytes.Buffer
	err := Run(context.Background(), cfg(t, ts.URL), slog.New(slog.NewTextHandler(io.Discard, nil)), &out, true)
	// one query is a 404: metrics from the healthy one are still written, but --once reports failure
	if err == nil {
		t.Fatal("expected failure for the missing MBean")
	}
	if !strings.Contains(out.String(), "s.java.lang.Memory.HeapMemoryUsage.used 42 1700000000\n") {
		t.Fatalf("output %q", out.String())
	}
}

func TestAuthFailureIsReported(t *testing.T) {
	ts := jolokiaStub(t, "someone-else")
	defer ts.Close()
	var out bytes.Buffer
	if err := Run(context.Background(), cfg(t, ts.URL), slog.New(slog.NewTextHandler(io.Discard, nil)), &out, true); err == nil || out.Len() != 0 {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
}

type recorder struct {
	hadDeadline bool
	n           int
}

func (r *recorder) Name() string { return "rec" }
func (r *recorder) Close() error { return nil }
func (r *recorder) Write(ctx context.Context, ms []metric.Metric) error {
	_, r.hadDeadline = ctx.Deadline()
	r.n = len(ms)
	return nil
}

type readerFunc func(context.Context, []jolokia.Read) ([]jolokia.Result, error)

func (f readerFunc) Read(ctx context.Context, r []jolokia.Read) ([]jolokia.Result, error) {
	return f(ctx, r)
}

// The Jolokia timeout must not be inherited by the output writes.
func TestWritesDoNotInheritCollectTimeout(t *testing.T) {
	srv := config.Server{Name: "s", Timeout: config.Duration{Duration: time.Minute}, Queries: []config.Query{{Obj: "a:b=c"}}}
	rd := readerFunc(func(context.Context, []jolokia.Read) ([]jolokia.Result, error) {
		return []jolokia.Result{{Value: map[string]any{"V": 1.0}}}, nil
	})
	rec := &recorder{}
	if !poll(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), rd, srv, []output.Output{rec}) {
		t.Fatal("poll failed")
	}
	if rec.n != 1 || rec.hadDeadline {
		t.Fatalf("metrics=%d hadDeadline=%v", rec.n, rec.hadDeadline)
	}
}

// A jmxUrl server is served by the Java helper (here a fake one) and flows
// through the same collection and output path as a Jolokia server.
func TestNativeJMXServer(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "java")
	script := "#!/bin/bash\nwhile IFS= read -r line; do id=$(echo \"$line\" | cut -d' ' -f2); " +
		"echo \"{\\\"id\\\":$id,\\\"value\\\":{\\\"HeapMemoryUsage\\\":{\\\"used\\\":7}}}\"; done\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil { // #nosec G306 -- must be executable
		t.Fatal(err)
	}
	c, err := config.Parse([]byte(`{"jmxBridge":{"java":"` + fake + `"},"servers":[{"name":"n","jmxUrl":"service:jmx:rmi:///jndi/rmi://h:1/jmxrmi",
	 "queries":[{"obj":"java.lang:type=Memory","attr":["HeapMemoryUsage"]}]}],"outputs":[{"type":"stdout"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Run(context.Background(), c, slog.New(slog.NewTextHandler(io.Discard, nil)), &out, true); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "n.java.lang.Memory.HeapMemoryUsage.used 7 ") {
		t.Fatalf("output %q", out.String())
	}
}
