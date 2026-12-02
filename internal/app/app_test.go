package app

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hbenali/gmxtrans/internal/config"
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
