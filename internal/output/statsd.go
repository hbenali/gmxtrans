package output

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

// maxDatagram keeps each UDP packet under a typical 1500 byte MTU.
const maxDatagram = 1400

type statsd struct {
	name, addr, prefix string
	timeout            config.Duration
}

func newStatsd(c config.Output) *statsd {
	return &statsd{name: c.Name, addr: c.Address, prefix: c.Prefix, timeout: c.Timeout}
}

func (s *statsd) Name() string { return s.name }
func (s *statsd) Close() error { return nil }

// Write sends every metric as a gauge ("path:value|g"), several per datagram.
func (s *statsd) Write(ctx context.Context, ms []metric.Metric) error {
	if len(ms) == 0 {
		return nil
	}
	d := net.Dialer{Timeout: s.timeout.Duration}
	conn, err := d.DialContext(ctx, "udp", s.addr)
	if err != nil {
		return fmt.Errorf("statsd %s: %w", s.name, err)
	}
	defer func() { _ = conn.Close() }()
	for _, pkt := range s.packets(ms) {
		if _, err := conn.Write([]byte(pkt)); err != nil {
			return fmt.Errorf("statsd %s: %w", s.name, err)
		}
	}
	return nil
}

func (s *statsd) packets(ms []metric.Metric) []string {
	var out []string
	var b strings.Builder
	for _, m := range ms {
		p := m.Path()
		if s.prefix != "" {
			p = metric.SanitizePath(s.prefix) + "." + p
		}
		line := p + ":" + strconv.FormatFloat(m.Value, 'f', -1, 64) + "|g"
		if b.Len() > 0 && b.Len()+1+len(line) > maxDatagram {
			out = append(out, b.String())
			b.Reset()
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}
