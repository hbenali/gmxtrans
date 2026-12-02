package output

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

// formatLine renders the Graphite plaintext protocol: "path value unix-ts\n".
func formatLine(prefix string, m metric.Metric) string {
	p := m.Path()
	if prefix != "" {
		p = metric.SanitizePath(prefix) + "." + p
	}
	return p + " " + strconv.FormatFloat(m.Value, 'f', -1, 64) + " " + strconv.FormatInt(m.Time.Unix(), 10) + "\n"
}

type graphite struct {
	name, addr, prefix string
	timeout            config.Duration
}

func newGraphite(c config.Output) *graphite {
	return &graphite{name: c.Name, addr: c.Address, prefix: c.Prefix, timeout: c.Timeout}
}

func (g *graphite) Name() string { return g.name }
func (g *graphite) Close() error { return nil }

// Write opens a short-lived TCP connection per batch: simple and robust
// against carbon restarts, and a poll happens at most once a few seconds.
func (g *graphite) Write(ctx context.Context, ms []metric.Metric) error {
	if len(ms) == 0 {
		return nil
	}
	d := net.Dialer{Timeout: g.timeout.Duration}
	conn, err := d.DialContext(ctx, "tcp", g.addr)
	if err != nil {
		return fmt.Errorf("graphite %s: %w", g.name, err)
	}
	defer func() { _ = conn.Close() }()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(timeNow().Add(g.timeout.Duration))
	}
	w := bufio.NewWriter(conn)
	for _, m := range ms {
		if _, err := io.WriteString(w, formatLine(g.prefix, m)); err != nil {
			return fmt.Errorf("graphite %s: %w", g.name, err)
		}
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("graphite %s: %w", g.name, err)
	}
	return nil
}
