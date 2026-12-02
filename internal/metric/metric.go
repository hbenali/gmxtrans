// Package metric holds the value type shared by collectors and outputs.
package metric

import (
	"strings"
	"time"
)

// Metric is one numeric sample. Name is a dotted path below the server name,
// e.g. "java.lang.Memory.HeapMemoryUsage.used".
type Metric struct {
	Server string
	Name   string
	Value  float64
	Time   time.Time
}

// Path returns "<server>.<name>", the key outputs such as Graphite use.
func (m Metric) Path() string { return Sanitize(m.Server) + "." + m.Name }

// Sanitize makes s safe as ONE segment of a dotted path: every character
// outside [A-Za-z0-9_-] becomes '_', so a segment can never inject a '.', a
// space or a newline into a line protocol.
func Sanitize(s string) string { return sanitize(s, false) }

// SanitizePath is Sanitize but keeps '.', for values the user already wrote
// as a dotted path (a JMX domain such as "java.lang", a resultAlias).
func SanitizePath(s string) string { return sanitize(s, true) }

func sanitize(s string, keepDot bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		case r == '.' && keepDot:
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}
