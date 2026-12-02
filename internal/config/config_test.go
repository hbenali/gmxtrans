package config

import (
	"strings"
	"testing"
	"time"
)

const good = `{"interval":"30s","servers":[{"name":"a","url":"http://h:8778/jolokia","queries":[{"obj":"java.lang:type=Memory"}]}],"outputs":[{"type":"stdout"}]}`

func TestParseDefaults(t *testing.T) {
	c, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if c.Servers[0].Interval.Duration != 30*time.Second || c.Outputs[0].Name != "stdout" || c.Servers[0].Timeout.Duration != DefaultTimeout {
		t.Fatalf("%+v", c)
	}
}

func TestPasswordEnv(t *testing.T) {
	t.Setenv("GMX_PW", "s3cret")
	c, err := Parse([]byte(strings.Replace(good, `"name":"a"`, `"name":"a","passwordEnv":"GMX_PW"`, 1)))
	if err != nil || c.Servers[0].Password != "s3cret" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestRejects(t *testing.T) {
	for name, doc := range map[string]string{
		"unknown field": strings.Replace(good, `"obj"`, `"resultAlais":"x","obj"`, 1),
		"bad url":       strings.Replace(good, "http://h:8778/jolokia", "ftp://h", 1),
		"bad obj":       strings.Replace(good, "java.lang:type=Memory", "nocolon", 1),
		"no outputs":    strings.Replace(good, `[{"type":"stdout"}]`, `[]`, 1),
		"bad type":      strings.Replace(good, `"stdout"`, `"kafka"`, 1),
		"unknown out":   strings.Replace(good, `"name":"a"`, `"name":"a","outputs":["zz"]`, 1),
		"trailing":      good + `{}`,
		"missing env":   strings.Replace(good, `"name":"a"`, `"name":"a","passwordEnv":"GMX_NOPE_UNSET"`, 1),
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestOutputValidation(t *testing.T) {
	wrap := func(out string) string {
		return strings.Replace(good, `[{"type":"stdout"}]`, "["+out+"]", 1)
	}
	for name, out := range map[string]string{ // #nosec G101 -- test fixtures, no real credentials
		"statsd ok":        `{"type":"statsd","address":"h:8125"}`,
		"ganglia ok":       `{"type":"ganglia","address":"h:8649"}`,
		"influx v2 ok":     `{"type":"influxdb","url":"http://h:8086","bucket":"b","token":"t"}`,
		"influx v1 ok":     `{"type":"influxdb","url":"http://h:8086","database":"d"}`,
		"kafka ok":         `{"type":"kafka","brokers":["h:9092"],"topic":"t"}`,
		"statsd no addr":   `{"type":"statsd"}!`,
		"influx both":      `{"type":"influxdb","url":"http://h","bucket":"b","database":"d"}!`,
		"influx neither":   `{"type":"influxdb","url":"http://h"}!`,
		"influx bad url":   `{"type":"influxdb","url":"h:8086","bucket":"b"}!`,
		"influx token+env": `{"type":"influxdb","url":"http://h","bucket":"b","token":"x","tokenEnv":"Y"}!`,
		"influx env unset": `{"type":"influxdb","url":"http://h","bucket":"b","tokenEnv":"GMX_UNSET_TOKEN"}!`,
		"kafka no topic":   `{"type":"kafka","brokers":["h:9092"]}!`,
		"graphite no port": `{"type":"graphite","address":"graphite.example.org"}!`,
		"listen no port":   `{"type":"prometheus","listen":"9101"}!`,
		"kafka bad broker": `{"type":"kafka","brokers":["h"],"topic":"t"}!`,
		"listen ok":        `{"type":"prometheus","listen":":9101"}`,
		"kafka no brokers": `{"type":"kafka","topic":"t"}!`,
	} {
		wantErr := strings.HasSuffix(out, "!")
		_, err := Parse([]byte(wrap(strings.TrimSuffix(out, "!"))))
		if (err != nil) != wantErr {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestInfluxTokenEnv(t *testing.T) {
	t.Setenv("GMX_INFLUX_TOKEN", "abc")
	c, err := Parse([]byte(strings.Replace(good, `{"type":"stdout"}`, `{"type":"influxdb","url":"http://h","bucket":"b","tokenEnv":"GMX_INFLUX_TOKEN"}`, 1)))
	if err != nil || c.Outputs[0].Token != "abc" {
		t.Fatalf("%v %+v", err, c)
	}
}

func TestJMXURL(t *testing.T) {
	native := strings.Replace(good, `"url":"http://h:8778/jolokia"`, `"jmxUrl":"service:jmx:rmi:///jndi/rmi://h:9999/jmxrmi"`, 1)
	if _, err := Parse([]byte(native)); err != nil {
		t.Fatalf("native JMX server rejected: %v", err)
	}
	for name, doc := range map[string]string{
		"both":      strings.Replace(native, `"jmxUrl"`, `"url":"http://h/j","jmxUrl"`, 1),
		"neither":   strings.Replace(good, `"url":"http://h:8778/jolokia",`, ``, 1),
		"bad jmx":   strings.Replace(native, "service:jmx:", "rmi:", 1),
		"bad field": strings.Replace(native, `"servers"`, `"jmxBridge":{"jav":"x"},"servers"`, 1),
	} {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	c, err := Parse([]byte(strings.Replace(native, `"servers"`, `"jmxBridge":{"java":"/opt/jdk/bin/java","classpath":["a.jar"],"jvmOptions":["-Xmx64m"]},"servers"`, 1)))
	if err != nil || c.JMXBridge.Java != "/opt/jdk/bin/java" || len(c.JMXBridge.JVMOptions) != 1 {
		t.Fatalf("%v %+v", err, c.JMXBridge)
	}
}
