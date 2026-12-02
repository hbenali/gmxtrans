package output

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strconv"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

// Ganglia gmetric wire format (gmond 3.1+): XDR, one "metadata" datagram
// (id 128) then one "value" datagram (id 133) per metric. Each metric is sent
// with the server name as the spoofed host, so gmond groups it under that host.
const (
	gangliaMetadata = 128
	gangliaString   = 133
	gangliaTmax     = 60
)

type ganglia struct {
	name, addr, prefix string
	timeout            config.Duration
}

func newGanglia(c config.Output) *ganglia {
	return &ganglia{name: c.Name, addr: c.Address, prefix: c.Prefix, timeout: c.Timeout}
}

func (g *ganglia) Name() string { return g.name }
func (g *ganglia) Close() error { return nil }

func xdrInt(b *bytes.Buffer, v uint32) { _ = binary.Write(b, binary.BigEndian, v) }

func xdrString(b *bytes.Buffer, s string) {
	xdrInt(b, uint32(len(s))) // #nosec G115 -- metric names are short
	b.WriteString(s)
	for i := len(s); i%4 != 0; i++ {
		b.WriteByte(0)
	}
}

// encode returns the metadata and value datagrams of one metric.
func (g *ganglia) encode(m metric.Metric) (meta, val []byte) {
	name := m.Name
	if g.prefix != "" {
		name = metric.SanitizePath(g.prefix) + "." + name
	}
	host := m.Server + ":" + m.Server // "ip:hostname" spoof syntax
	value := strconv.FormatFloat(m.Value, 'f', -1, 64)

	var b bytes.Buffer
	xdrInt(&b, gangliaMetadata)
	xdrString(&b, host)
	xdrString(&b, name)
	xdrInt(&b, 1) // spoof
	xdrString(&b, "double")
	xdrString(&b, name)
	xdrString(&b, "") // units
	xdrInt(&b, 3)     // slope: both
	xdrInt(&b, gangliaTmax)
	xdrInt(&b, 0) // dmax: never expire
	xdrInt(&b, 0) // no extra elements
	meta = append(meta, b.Bytes()...)

	b.Reset()
	xdrInt(&b, gangliaString)
	xdrString(&b, host)
	xdrString(&b, name)
	xdrInt(&b, 1) // spoof
	xdrString(&b, "%s")
	xdrString(&b, value)
	return meta, append(val, b.Bytes()...)
}

func (g *ganglia) Write(ctx context.Context, ms []metric.Metric) error {
	if len(ms) == 0 {
		return nil
	}
	d := net.Dialer{Timeout: g.timeout.Duration}
	conn, err := d.DialContext(ctx, "udp", g.addr)
	if err != nil {
		return fmt.Errorf("ganglia %s: %w", g.name, err)
	}
	defer func() { _ = conn.Close() }()
	for _, m := range ms {
		meta, val := g.encode(m)
		for _, pkt := range [][]byte{meta, val} {
			if _, err := conn.Write(pkt); err != nil {
				return fmt.Errorf("ganglia %s: %w", g.name, err)
			}
		}
	}
	return nil
}
