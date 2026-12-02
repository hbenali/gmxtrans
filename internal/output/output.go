// Package output sends metrics to their destinations.
package output

import (
	"context"
	"fmt"
	"io"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

// Output is a metrics destination.
type Output interface {
	Name() string
	Write(ctx context.Context, ms []metric.Metric) error
	Close() error
}

// New builds the output described by c. stdout is where the "stdout" type writes.
func New(c config.Output, stdout io.Writer) (Output, error) {
	switch c.Type {
	case "graphite":
		return newGraphite(c), nil
	case "statsd":
		return newStatsd(c), nil
	case "influxdb":
		return newInflux(c), nil
	case "ganglia":
		return newGanglia(c), nil
	case "kafka":
		return newKafka(c)
	case "prometheus":
		return newPrometheus(c)
	case "stdout":
		return &stdoutOut{name: c.Name, prefix: c.Prefix, w: stdout}, nil
	}
	return nil, fmt.Errorf("unknown output type %q", c.Type)
}
