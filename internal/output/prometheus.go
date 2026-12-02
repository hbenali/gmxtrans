package output

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

type sample struct {
	name, server string
	value        float64
	seen         time.Time
}

// prometheus keeps the latest value of every series and serves them on
// /metrics (pull model). Series not refreshed within ttl disappear, so a
// stopped server does not report stale numbers forever.
type prometheus struct {
	name, prefix string
	ttl          time.Duration
	mu           sync.Mutex
	series       map[string]sample
	ln           net.Listener
	srv          *http.Server
}

func newPrometheus(c config.Output) (*prometheus, error) {
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return nil, fmt.Errorf("prometheus %s: %w", c.Name, err)
	}
	p := &prometheus{name: c.Name, prefix: c.Prefix, ttl: c.TTL.Duration, series: map[string]sample{}, ln: ln}
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", p.serve)
	p.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = p.srv.Serve(ln) }()
	return p, nil
}

func (p *prometheus) Name() string { return p.name }

// Addr is the address actually bound (useful with ":0").
func (p *prometheus) Addr() string { return p.ln.Addr().String() }

func (p *prometheus) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := p.srv.Shutdown(ctx)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (p *prometheus) Write(_ context.Context, ms []metric.Metric) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := timeNow()
	for _, m := range ms {
		name := promName(p.prefix, m.Name)
		p.series[name+"\x00"+m.Server] = sample{name: name, server: m.Server, value: m.Value, seen: now}
	}
	return nil
}

func (p *prometheus) serve(w http.ResponseWriter, _ *http.Request) {
	p.mu.Lock()
	cutoff := timeNow().Add(-p.ttl)
	var all []sample
	for k, s := range p.series {
		if s.seen.Before(cutoff) {
			delete(p.series, k)
			continue
		}
		all = append(all, s)
	}
	p.mu.Unlock()

	sort.Slice(all, func(i, j int) bool {
		if all[i].name != all[j].name {
			return all[i].name < all[j].name
		}
		return all[i].server < all[j].server
	})
	var b strings.Builder
	last := ""
	for _, s := range all {
		if s.name != last {
			b.WriteString("# TYPE " + s.name + " gauge\n")
			last = s.name
		}
		b.WriteString(s.name + `{server="` + escapeLabel(s.server) + `"} ` + strconv.FormatFloat(s.value, 'g', -1, 64) + "\n")
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// promName maps a dotted path to [a-zA-Z_:][a-zA-Z0-9_:]*.
func promName(prefix, name string) string {
	if prefix != "" {
		name = prefix + "_" + name
	}
	var b strings.Builder
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == ':':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func escapeLabel(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s)
}
