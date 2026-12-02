// Package collect turns Jolokia read results into metrics.
package collect

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/jolokia"
	"github.com/hbenali/gmxtrans/internal/metric"
)

// Reader is what Collect needs from a Jolokia client.
type Reader interface {
	Read(ctx context.Context, reads []jolokia.Read) ([]jolokia.Result, error)
}

// Collect runs every query of srv in one request. A query that fails does not
// stop the others: its error is returned in errs while the metrics of the
// healthy queries are still returned. err is set when nothing could be read.
func Collect(ctx context.Context, r Reader, srv config.Server, now time.Time) (ms []metric.Metric, errs []error, err error) {
	reads := make([]jolokia.Read, len(srv.Queries))
	for i, q := range srv.Queries {
		reads[i] = jolokia.Read{MBean: q.Obj, Attr: q.Attr}
	}
	res, err := r.Read(ctx, reads)
	if err != nil {
		return nil, nil, err
	}
	for i, q := range srv.Queries {
		if res[i].Err != nil {
			errs = append(errs, res[i].Err)
			continue
		}
		ts := res[i].Timestamp
		if ts.IsZero() {
			ts = now
		}
		got, qerr := query(srv.Name, q, res[i].Value, ts)
		if qerr != nil {
			errs = append(errs, qerr)
			continue
		}
		ms = append(ms, got...)
	}
	return ms, errs, nil
}

func query(server string, q config.Query, value any, ts time.Time) ([]metric.Metric, error) {
	var out []metric.Metric
	emit := func(mbean string, attrPath []string, f float64) {
		if !keep(q.Keys, attrPath) {
			return
		}
		parts := append(baseName(q, mbean), sanitizeAll(attrPath)...)
		out = append(out, metric.Metric{Server: server, Name: strings.Join(parts, "."), Value: f, Time: ts})
	}

	if strings.ContainsAny(q.Obj, "*?") {
		m, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s: expected a map of MBeans for a pattern", q.Obj)
		}
		for _, mb := range sortedKeys(m) {
			flatten(nil, m[mb], func(p []string, f float64) { emit(mb, p, f) })
		}
		return out, nil
	}
	if _, isMap := value.(map[string]any); !isMap && len(q.Attr) == 1 {
		value = map[string]any{q.Attr[0]: value}
	}
	flatten(nil, value, func(p []string, f float64) { emit(q.Obj, p, f) })
	return out, nil
}

// keep applies the "keys" filter to the part of the path below the attribute.
// Scalar attributes (nothing below the attribute name) always pass.
func keep(keys, path []string) bool {
	if len(keys) == 0 || len(path) <= 1 {
		return true
	}
	last := path[len(path)-1]
	for _, k := range keys {
		if k == last {
			return true
		}
	}
	return false
}

// flatten walks maps and lists and emits every numeric (or boolean) leaf.
// Strings and nulls are skipped: they are not metrics.
func flatten(path []string, v any, emit func([]string, float64)) {
	switch x := v.(type) {
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			emit(path, x)
		}
	case bool:
		if x {
			emit(path, 1)
		} else {
			emit(path, 0)
		}
	case map[string]any:
		for _, k := range sortedKeys(x) {
			flatten(append(path[:len(path):len(path)], k), x[k], emit)
		}
	case []any:
		for i, e := range x {
			flatten(append(path[:len(path):len(path)], strconv.Itoa(i)), e, emit)
		}
	}
}

// baseName builds the leading part of the metric name: the alias (or the JMX
// domain) followed by the MBean properties selected by typeNames (all of them,
// in order, when typeNames is empty).
func baseName(q config.Query, mbean string) []string {
	domain, props := splitMBean(mbean)
	first := metric.SanitizePath(domain)
	if q.ResultAlias != "" {
		first = metric.SanitizePath(q.ResultAlias)
	}
	parts := []string{first}
	if len(q.TypeNames) == 0 {
		if q.ResultAlias == "" {
			for _, p := range props {
				parts = append(parts, metric.Sanitize(p.value))
			}
		}
		return parts
	}
	for _, tn := range q.TypeNames {
		for _, p := range props {
			if p.key == tn {
				parts = append(parts, metric.Sanitize(p.value))
			}
		}
	}
	return parts
}

type prop struct{ key, value string }

// splitMBean splits "domain:k1=v1,k2=\"v,2\"" into the domain and its
// properties, honouring quoted values and stripping the quotes.
func splitMBean(name string) (string, []prop) {
	domain, rest, _ := strings.Cut(name, ":")
	var props []prop
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if k, v, ok := strings.Cut(cur.String(), "="); ok {
			props = append(props, prop{k, strings.Trim(v, `"`)})
		}
		cur.Reset()
	}
	for _, r := range rest {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case r == ',' && !inQuote:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return domain, props
}

func sanitizeAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = metric.Sanitize(s)
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
