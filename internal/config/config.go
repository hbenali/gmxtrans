// Package config loads and validates the JSON configuration file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"
)

// Defaults applied when a field is omitted.
const (
	DefaultInterval = 60 * time.Second
	DefaultTimeout  = 10 * time.Second
	DefaultTTL      = 5 * time.Minute
)

// Duration unmarshals from "30s" style strings or from a number of seconds.
type Duration struct{ time.Duration }

// UnmarshalJSON implements json.Unmarshaler.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch x := v.(type) {
	case float64:
		d.Duration = time.Duration(x * float64(time.Second))
	case string:
		p, err := time.ParseDuration(x)
		if err != nil {
			return err
		}
		d.Duration = p
	default:
		return fmt.Errorf("duration must be a string like \"30s\" or a number of seconds")
	}
	if d.Duration < 0 {
		return errors.New("duration must not be negative")
	}
	return nil
}

// Config is the whole file.
type Config struct {
	Interval Duration `json:"interval"`
	Servers  []Server `json:"servers"`
	Outputs  []Output `json:"outputs"`
	// JMXBridge configures the Java helper used by servers that set jmxUrl.
	JMXBridge JMXBridge `json:"jmxBridge"`
}

// JMXBridge describes how to start the Java helper for native JMX.
type JMXBridge struct {
	Java      string   `json:"java"`      // java executable (default "java", JDK 11+)
	Classpath []string `json:"classpath"` // extra jars, e.g. jmxremote_optional.jar for JMXMP
	// JVMOptions are appended after the built-in flags (timeouts, deserialization
	// filter), so a later -D overrides them.
	JVMOptions []string `json:"jvmOptions"`
}

// Server is one Jolokia endpoint and the queries to run against it.
type Server struct {
	Name        string   `json:"name"`
	URL         string   `json:"url"`    // Jolokia endpoint (http/https)
	JMXURL      string   `json:"jmxUrl"` // native JMX service URL (RMI, JMXMP); instead of url
	Username    string   `json:"username"`
	Password    string   `json:"password"`
	PasswordEnv string   `json:"passwordEnv"` // read the password from this environment variable
	Interval    Duration `json:"interval"`
	Timeout     Duration `json:"timeout"`
	Queries     []Query  `json:"queries"`
	Outputs     []string `json:"outputs"` // output names; empty = all
}

// Query is one JMX read.
type Query struct {
	Obj         string   `json:"obj"`         // MBean name or pattern, e.g. java.lang:type=Memory
	Attr        []string `json:"attr"`        // attributes; empty = all
	Keys        []string `json:"keys"`        // keep only these keys of composite attributes
	ResultAlias string   `json:"resultAlias"` // replaces the domain in the metric name
	TypeNames   []string `json:"typeNames"`   // MBean properties appended to the metric name
}

// Output is one destination.
type Output struct {
	Name    string   `json:"name"` // defaults to Type
	Type    string   `json:"type"` // graphite | statsd | influxdb | ganglia | kafka | prometheus | stdout
	Address string   `json:"address"`
	Prefix  string   `json:"prefix"`
	Listen  string   `json:"listen"`
	TTL     Duration `json:"ttl"`
	Timeout Duration `json:"timeout"`

	// influxdb: v2 needs url+bucket(+org, token); v1 needs url+database.
	URL         string `json:"url"`
	Org         string `json:"org"`
	Bucket      string `json:"bucket"`
	Database    string `json:"database"`
	Token       string `json:"token"`
	TokenEnv    string `json:"tokenEnv"` // read the token from this environment variable
	Username    string `json:"username"`
	Password    string `json:"password"`
	PasswordEnv string `json:"passwordEnv"`
	Measurement string `json:"measurement"` // influxdb: fixed measurement name; default = metric name

	// kafka
	Brokers []string `json:"brokers"`
	Topic   string   `json:"topic"`
}

// Load reads, decodes and validates path. Unknown fields are an error so that
// a typo such as "resultAlais" is not silently ignored.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the path is the operator's own --config argument
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// Parse decodes and validates a configuration document.
func Parse(b []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var c Config
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if dec.More() {
		return nil, errors.New("config: trailing data after the JSON document")
	}
	if err := c.normalize(); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return &c, nil
}

func (c *Config) normalize() error {
	if c.Interval.Duration == 0 {
		c.Interval.Duration = DefaultInterval
	}
	if len(c.Servers) == 0 {
		return errors.New("no servers configured")
	}
	if len(c.Outputs) == 0 {
		return errors.New("no outputs configured")
	}
	outs := map[string]bool{}
	for i := range c.Outputs {
		o := &c.Outputs[i]
		if o.Name == "" {
			o.Name = o.Type
		}
		if outs[o.Name] {
			return fmt.Errorf("outputs[%d]: duplicate output name %q (set \"name\")", i, o.Name)
		}
		outs[o.Name] = true
		if o.Timeout.Duration == 0 {
			o.Timeout.Duration = DefaultTimeout
		}
		if o.TTL.Duration == 0 {
			o.TTL.Duration = DefaultTTL
		}
		switch o.Type {
		case "graphite":
			if err := hostPort(i, o.Name, "address", o.Address); err != nil {
				return err
			}
		case "statsd", "ganglia":
			if err := hostPort(i, o.Name, "address", o.Address); err != nil {
				return err
			}
		case "influxdb":
			if err := o.checkInflux(i); err != nil {
				return err
			}
		case "kafka":
			if len(o.Brokers) == 0 || o.Topic == "" {
				return fmt.Errorf("outputs[%d] (%s): brokers and topic are required", i, o.Name)
			}
			for _, b := range o.Brokers {
				if err := hostPort(i, o.Name, "brokers entry", b); err != nil {
					return err
				}
			}
		case "prometheus":
			if err := hostPort(i, o.Name, "listen", o.Listen); err != nil {
				return err
			}
		case "stdout":
		default:
			return fmt.Errorf("outputs[%d]: unknown type %q (graphite, statsd, influxdb, ganglia, kafka, prometheus, stdout)", i, o.Type)
		}
	}
	names := map[string]bool{}
	for i := range c.Servers {
		s := &c.Servers[i]
		if s.Name == "" {
			return fmt.Errorf("servers[%d]: name is required", i)
		}
		if names[s.Name] {
			return fmt.Errorf("servers[%d]: duplicate server name %q", i, s.Name)
		}
		names[s.Name] = true
		switch {
		case s.URL != "" && s.JMXURL != "":
			return fmt.Errorf("servers[%d] (%s): set url (Jolokia) or jmxUrl (native JMX), not both", i, s.Name)
		case s.JMXURL != "":
			if !strings.HasPrefix(s.JMXURL, "service:jmx:") {
				return fmt.Errorf("servers[%d] (%s): jmxUrl must start with service:jmx:, got %q", i, s.Name, s.JMXURL)
			}
		default:
			u, err := url.Parse(s.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("servers[%d] (%s): url must be an http(s) Jolokia URL (or set jmxUrl), got %q", i, s.Name, s.URL)
			}
		}
		if s.Password != "" && s.PasswordEnv != "" {
			return fmt.Errorf("servers[%d] (%s): set password or passwordEnv, not both", i, s.Name)
		}
		if s.PasswordEnv != "" {
			v, ok := os.LookupEnv(s.PasswordEnv)
			if !ok {
				return fmt.Errorf("servers[%d] (%s): environment variable %s is not set", i, s.Name, s.PasswordEnv)
			}
			s.Password = v
		}
		if s.Interval.Duration == 0 {
			s.Interval = c.Interval
		}
		if s.Timeout.Duration == 0 {
			s.Timeout.Duration = DefaultTimeout
		}
		if len(s.Queries) == 0 {
			return fmt.Errorf("servers[%d] (%s): no queries", i, s.Name)
		}
		for j, q := range s.Queries {
			if !strings.Contains(q.Obj, ":") {
				return fmt.Errorf("servers[%d].queries[%d]: obj %q must look like domain:key=value", i, j, q.Obj)
			}
		}
		for _, n := range s.Outputs {
			if !outs[n] {
				return fmt.Errorf("servers[%d] (%s): unknown output %q", i, s.Name, n)
			}
		}
	}
	return nil
}

func (o *Output) checkInflux(i int) error {
	u, err := url.Parse(o.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("outputs[%d] (%s): url must be an http(s) InfluxDB URL, got %q", i, o.Name, o.URL)
	}
	if (o.Bucket == "") == (o.Database == "") {
		return fmt.Errorf("outputs[%d] (%s): set exactly one of bucket (InfluxDB 2) or database (InfluxDB 1)", i, o.Name)
	}
	if o.Token != "" && o.TokenEnv != "" || o.Password != "" && o.PasswordEnv != "" {
		return fmt.Errorf("outputs[%d] (%s): set the secret directly or through its *Env field, not both", i, o.Name)
	}
	for _, e := range []struct {
		env string
		dst *string
	}{{o.TokenEnv, &o.Token}, {o.PasswordEnv, &o.Password}} {
		if e.env == "" {
			continue
		}
		v, ok := os.LookupEnv(e.env)
		if !ok {
			return fmt.Errorf("outputs[%d] (%s): environment variable %s is not set", i, o.Name, e.env)
		}
		*e.dst = v
	}
	return nil
}

// hostPort checks that v is "host:port" (host may be empty, as in ":9101").
func hostPort(i int, name, field, v string) error {
	if v == "" {
		return fmt.Errorf("outputs[%d] (%s): %s is required", i, name, field)
	}
	if _, port, err := net.SplitHostPort(v); err != nil || port == "" {
		return fmt.Errorf("outputs[%d] (%s): %s must be host:port, got %q", i, name, field, v)
	}
	return nil
}
