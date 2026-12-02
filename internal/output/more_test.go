package output

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

func udpListener(t *testing.T) (*net.UDPConn, string) {
	t.Helper()
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, c.LocalAddr().String()
}

func readUDP(t *testing.T, c *net.UDPConn) []byte {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 4096)
	n, _, err := c.ReadFromUDP(buf)
	if err != nil {
		t.Fatal(err)
	}
	return buf[:n]
}

func TestStatsd(t *testing.T) {
	c, addr := udpListener(t)
	o, _ := New(config.Output{Name: "s", Type: "statsd", Address: addr, Prefix: "dc1", Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	m2 := sample1
	m2.Name, m2.Value = "x.y", 3
	if err := o.Write(context.Background(), []metric.Metric{sample1, m2}); err != nil {
		t.Fatal(err)
	}
	if got := string(readUDP(t, c)); got != "dc1.web_1.java.lang.Memory.used:1234.5|g\ndc1.web_1.x.y:3|g" {
		t.Fatalf("%q", got)
	}
}

func TestStatsdSplitsDatagrams(t *testing.T) {
	s := &statsd{}
	var ms []metric.Metric
	for i := 0; i < 200; i++ {
		ms = append(ms, sample1)
	}
	pk := s.packets(ms)
	if len(pk) < 2 {
		t.Fatalf("expected several datagrams, got %d", len(pk))
	}
	n := 0
	for _, p := range pk {
		if len(p) > maxDatagram {
			t.Fatalf("datagram of %d bytes", len(p))
		}
		n += strings.Count(p, "|g")
	}
	if n != 200 {
		t.Fatalf("lost metrics: %d", n)
	}
}

func TestInfluxV2AndEscaping(t *testing.T) {
	var gotAuth, gotPath, gotQuery, gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotAuth, gotPath, gotQuery, gotBody = r.Header.Get("Authorization"), r.URL.Path, r.URL.RawQuery, string(b)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	o, _ := New(config.Output{Name: "i", Type: "influxdb", URL: ts.URL, Org: "o", Bucket: "b", Token: "tok", Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	m := sample1
	m.Server = "web,1 =x"
	if err := o.Write(context.Background(), []metric.Metric{m}); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Token tok" || gotPath != "/api/v2/write" || !strings.Contains(gotQuery, "bucket=b") {
		t.Fatalf("%q %q %q", gotAuth, gotPath, gotQuery)
	}
	if gotBody != `java.lang.Memory.used,server=web\,1\ \=x value=1234.5 1700000000`+"\n" {
		t.Fatalf("%q", gotBody)
	}
}

func TestInfluxV1FixedMeasurementAndError(t *testing.T) {
	var gotUser, gotBody string
	status := http.StatusNoContent
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, _, _ = r.BasicAuth()
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "boom")
	}))
	defer ts.Close()
	o, _ := New(config.Output{Name: "i", Type: "influxdb", URL: ts.URL, Database: "db", Username: "u", Password: "p", Measurement: "jmx", Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err != nil {
		t.Fatal(err)
	}
	if gotUser != "u" || gotBody != "jmx,server=web\\ 1 java.lang.Memory.used=1234.5 1700000000\n" {
		t.Fatalf("%q %q", gotUser, gotBody)
	}
	status = http.StatusBadRequest
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err=%v", err)
	}
}

func TestGangliaPackets(t *testing.T) {
	c, addr := udpListener(t)
	o, _ := New(config.Output{Name: "g", Type: "ganglia", Address: addr, Timeout: config.Duration{Duration: time.Second}}, io.Discard)
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err != nil {
		t.Fatal(err)
	}
	meta, val := readUDP(t, c), readUDP(t, c)
	if id := binary.BigEndian.Uint32(meta); id != 128 {
		t.Fatalf("metadata id %d", id)
	}
	if id := binary.BigEndian.Uint32(val); id != 133 {
		t.Fatalf("value id %d", id)
	}
	if len(meta)%4 != 0 || len(val)%4 != 0 {
		t.Fatal("XDR output must be 4-byte aligned")
	}
	if !bytes.Contains(val, []byte("1234.5")) || !bytes.Contains(meta, []byte("web 1:web 1")) {
		t.Fatalf("%q / %q", meta, val)
	}
}

func TestKafka(t *testing.T) {
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "jmx"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	o, err := New(config.Output{Name: "k", Type: "kafka", Brokers: c.ListenAddrs(), Topic: "jmx", Prefix: "dc1", Timeout: config.Duration{Duration: 5 * time.Second}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close() }()
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err != nil {
		t.Fatal(err)
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...), kgo.ConsumeTopics("jmx"), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recs := cl.PollFetches(ctx).Records()
	if len(recs) != 1 {
		t.Fatalf("got %d records", len(recs))
	}
	var m kafkaMessage
	if err := json.Unmarshal(recs[0].Value, &m); err != nil {
		t.Fatal(err)
	}
	if string(recs[0].Key) != "web 1" || m.Name != "dc1.java.lang.Memory.used" || m.Value != 1234.5 || m.Time != 1700000000 {
		t.Fatalf("%s key=%s", recs[0].Value, recs[0].Key)
	}
}

func TestKafkaUnreachableTimesOut(t *testing.T) {
	o, err := New(config.Output{Name: "k", Type: "kafka", Brokers: []string{"127.0.0.1:1"}, Topic: "t", Timeout: config.Duration{Duration: 500 * time.Millisecond}}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = o.Close() }()
	start := time.Now()
	if err := o.Write(context.Background(), []metric.Metric{sample1}); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}
