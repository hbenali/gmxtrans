package output

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/hbenali/gmxtrans/internal/metric"
)

var timeNow = time.Now

// stdoutOut prints Graphite-format lines; handy for trying a configuration.
type stdoutOut struct {
	name, prefix string
	mu           sync.Mutex
	w            io.Writer
}

func (s *stdoutOut) Name() string { return s.name }
func (s *stdoutOut) Close() error { return nil }

func (s *stdoutOut) Write(_ context.Context, ms []metric.Metric) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range ms {
		if _, err := io.WriteString(s.w, formatLine(s.prefix, m)); err != nil {
			return err
		}
	}
	return nil
}
