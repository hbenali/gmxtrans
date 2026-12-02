package output

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/metric"
)

type influx struct {
	name, endpoint, token, user, pass, measurement string
	http                                           *http.Client
}

func newInflux(c config.Output) *influx {
	q := url.Values{"precision": {"s"}}
	path := "/write" // InfluxDB 1.x
	if c.Bucket != "" {
		path = "/api/v2/write"
		q.Set("bucket", c.Bucket)
		if c.Org != "" {
			q.Set("org", c.Org)
		}
	} else {
		q.Set("db", c.Database)
	}
	return &influx{
		name: c.Name, token: c.Token, user: c.Username, pass: c.Password, measurement: c.Measurement,
		endpoint: strings.TrimRight(c.URL, "/") + path + "?" + q.Encode(),
		http:     &http.Client{Timeout: c.Timeout.Duration},
	}
}

func (i *influx) Name() string { return i.name }
func (i *influx) Close() error { return nil }

var (
	measurementEscaper = strings.NewReplacer(",", `\,`, " ", `\ `, "\n", `\n`)
	tagEscaper         = strings.NewReplacer(",", `\,`, " ", `\ `, "=", `\=`, "\n", `\n`)
)

// line renders InfluxDB line protocol: "<measurement>,server=<s> value=<v> <unix-ts>".
// Without a fixed measurement the metric name is the measurement.
func (i *influx) line(m metric.Metric) string {
	meas := m.Name
	if i.measurement != "" {
		meas = i.measurement
	}
	field := "value"
	if i.measurement != "" {
		field = m.Name // one measurement, one field per metric
	}
	return measurementEscaper.Replace(meas) + ",server=" + tagEscaper.Replace(m.Server) + " " +
		tagEscaper.Replace(field) + "=" + strconv.FormatFloat(m.Value, 'f', -1, 64) + " " + strconv.FormatInt(m.Time.Unix(), 10) + "\n"
}

func (i *influx) Write(ctx context.Context, ms []metric.Metric) error {
	if len(ms) == 0 {
		return nil
	}
	var body bytes.Buffer
	for _, m := range ms {
		body.WriteString(i.line(m))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, i.endpoint, &body)
	if err != nil {
		return fmt.Errorf("influxdb %s: %w", i.name, err)
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	switch {
	case i.token != "":
		req.Header.Set("Authorization", "Token "+i.token)
	case i.user != "":
		req.SetBasicAuth(i.user, i.pass)
	}
	resp, err := i.http.Do(req) // #nosec G704 -- the URL is the operator's own configuration
	if err != nil {
		return fmt.Errorf("influxdb %s: %w", i.name, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("influxdb %s: HTTP %s: %s", i.name, resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}
