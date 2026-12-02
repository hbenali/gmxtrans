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
