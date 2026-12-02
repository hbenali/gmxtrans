package output

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

var sample1 = metric.Metric{Server: "web 1", Name: "java.lang.Memory.used", Value: 1234.5, Time: time.Unix(1700000000, 0)}

func TestGraphite(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		l, _ := bufio.NewReader(c).ReadString('\n')
		got <- l
	}()
	o, err := New(config.Output{Name: "g", Type: "graphite", Address: ln.Addr().String(), Prefix: "dc1", Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err != nil {
		t.Fatal(err)
	}
	if l := <-got; l != "dc1.web_1.java.lang.Memory.used 1234.5 1700000000\n" {
		t.Fatalf("line %q", l)
	}
}

func TestGraphiteUnreachable(t *testing.T) {
	o, _ := New(config.Output{Name: "g", Type: "graphite", Address: "127.0.0.1:1", Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err == nil {
		t.Fatal("expected an error")
	}
}

func TestStdout(t *testing.T) {
	var b bytes.Buffer
	o, _ := New(config.Output{Name: "s", Type: "stdout"}, &b)
	_ = o.Write(context.Background(), []metric.Metric{sample1})
	if b.String() != "web_1.java.lang.Memory.used 1234.5 1700000000\n" {
		t.Fatalf("%q", b.String())
	}
}

func TestPrometheusScrapeAndTTL(t *testing.T) {
	o, err := New(config.Output{Name: "p", Type: "prometheus", Listen: "127.0.0.1:0", Prefix: "jmx", TTL: config.Duration{Duration: time.Minute}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close() }()
	addr := o.(*prometheus).Addr()
	_ = o.Write(context.Background(), []metric.Metric{sample1})
	body := scrape(t, addr)
	want := "# TYPE jmx_java_lang_Memory_used gauge\njmx_java_lang_Memory_used{server=\"web 1\"} 1234.5\n"
	if body != want {
		t.Fatalf("got %q want %q", body, want)
	}
	timeNow = func() time.Time { return time.Now().Add(2 * time.Minute) }
	defer func() { timeNow = time.Now }()
	if b := scrape(t, addr); b != "" {
		t.Fatalf("stale series not dropped: %q", b)
	}
}

func scrape(t *testing.T, addr string) string {
	t.Helper()
	r, err := http.Get("http://" + addr + "/metrics") // #nosec G107 -- local test server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	b, _ := io.ReadAll(r.Body)
	return strings.ReplaceAll(string(b), "\r", "")
}
