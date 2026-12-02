package jmxbridge

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hbenali/gmxtrans/internal/jolokia"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeJava writes an executable that stands in for `java`: it ignores its
// arguments and runs the given shell body.
func fakeJava(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "java")
	if err := os.WriteFile(p, []byte("#!/bin/bash\n"+body), 0o700); err != nil { // #nosec G306 -- test helper must be executable
		t.Fatal(err)
	}
	return p
}

const echoLoop = `
while IFS= read -r line; do
  id=$(echo "$line" | cut -d' ' -f2)
  case "$line" in
    *Boom*) echo "{\"id\":$id,\"error\":\"InstanceNotFoundException: boom\"}" ;;
    *) echo "{\"id\":$id,\"value\":{\"line\":\"$(echo "$line" | cut -d' ' -f3-)\"}}" ;;
  esac
done
`

func TestReadRoundTripAndEncoding(t *testing.T) {
	b := New(Options{Java: fakeJava(t, echoLoop)}, quiet())
	defer func() { _ = b.Close() }()
	tg := &Target{Bridge: b, URL: "service:jmx:rmi:///jndi/rmi://h:9/jmxrmi", User: "u ser", Pass: "p&w"}
	res, err := tg.Read(context.Background(), []jolokia.Read{
		{MBean: "java.lang:type=Memory", Attr: []string{"HeapMemoryUsage", "a,b"}},
		{MBean: "x:name=Boom"},
		{MBean: "java.lang:type=Threading"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := res[0].Value.(map[string]any)["line"].(string)
	want := "xservice%3Ajmx%3Armi%3A%2F%2F%2Fjndi%2Frmi%3A%2F%2Fh%3A9%2Fjmxrmi xu+ser xp%26w xjava.lang%3Atype%3DMemory xHeapMemoryUsage,a%2Cb"
	if got != want {
		t.Fatalf("encoded request:\n got %q\nwant %q", got, want)
	}
	if res[1].Err == nil || !strings.Contains(res[1].Err.Error(), "boom") {
		t.Fatalf("%+v", res[1])
	}
	if res[2].Err != nil || !strings.HasSuffix(res[2].Value.(map[string]any)["line"].(string), " x") {
		t.Fatalf("no-attribute request must send a bare x: %+v", res[2])
	}
}

func TestRestartAfterCrash(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "crashed")
	body := fmt.Sprintf(`
if [ ! -e %q ]; then touch %q; read line; exit 1; fi
%s`, marker, marker, echoLoop)
	b := New(Options{Java: fakeJava(t, body)}, quiet())
	defer func() { _ = b.Close() }()
	tg := &Target{Bridge: b, URL: "service:jmx:rmi://h", Pass: ""}
	reads := []jolokia.Read{{MBean: "a:b=c"}}
	if res, _ := tg.Read(context.Background(), reads); res[0].Err == nil {
		t.Fatal("the crashed helper must fail the request, not hang")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		res, _ := tg.Read(context.Background(), reads)
		if res[0].Err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper was not restarted: %v", res[0].Err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestContextCancelDoesNotHang(t *testing.T) {
	b := New(Options{Java: fakeJava(t, "read line; exec sleep 30")}, quiet())
	defer func() { _ = b.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, _ := (&Target{Bridge: b, URL: "service:jmx:rmi://h"}).Read(ctx, []jolokia.Read{{MBean: "a:b=c"}})
	if res[0].Err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %v", res[0].Err, time.Since(start))
	}
}

func TestMissingJava(t *testing.T) {
	b := New(Options{Java: "/nonexistent/java"}, quiet())
	res, _ := (&Target{Bridge: b, URL: "service:jmx:rmi://h"}).Read(context.Background(), []jolokia.Read{{MBean: "a:b=c"}})
	if res[0].Err == nil || !strings.Contains(res[0].Err.Error(), "JDK") {
		t.Fatalf("%v", res[0].Err)
	}
}

// Real JVM: a target with JMX-over-RMI enabled, read through the real helper.
func TestRealJVM(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil || testing.Short() {
		t.Skip("needs a JDK and is skipped with -short")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Target.java"), []byte(`
public class Target { public static void main(String[] a) throws Exception { Thread.sleep(60000); } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	target := exec.Command(java, // #nosec G204 -- test JVM
		"-Dcom.sun.management.jmxremote.port="+fmt.Sprint(port),
		"-Dcom.sun.management.jmxremote.rmi.port="+fmt.Sprint(port),
		"-Dcom.sun.management.jmxremote.authenticate=false",
		"-Dcom.sun.management.jmxremote.ssl=false",
		"-Djava.rmi.server.hostname=127.0.0.1",
		filepath.Join(dir, "Target.java"))
	if err := target.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = target.Process.Kill(); _ = target.Wait() }()

	b := New(Options{Java: java}, quiet())
	defer func() { _ = b.Close() }()
	tg := &Target{Bridge: b, URL: fmt.Sprintf("service:jmx:rmi:///jndi/rmi://127.0.0.1:%d/jmxrmi", port)}
	reads := []jolokia.Read{
		{MBean: "java.lang:type=Memory", Attr: []string{"HeapMemoryUsage"}},
		{MBean: "java.lang:type=GarbageCollector,name=*", Attr: []string{"CollectionCount"}},
		{MBean: "java.lang:type=Threading"},
		{MBean: "no.such:type=Bean", Attr: []string{"X"}},
		{MBean: "java.lang:type=Memory", Attr: []string{"NoSuchAttribute"}},
	}
	var res []jolokia.Result
	for deadline := time.Now().Add(60 * time.Second); ; {
		res, _ = tg.Read(context.Background(), reads)
		if res[0].Err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond) // the target JVM is still starting
	}
	if res[0].Err != nil {
		t.Fatalf("heap read: %v", res[0].Err)
	}
	heap := res[0].Value.(map[string]any)["HeapMemoryUsage"].(map[string]any)
	if used, _ := heap["used"].(float64); used <= 0 {
		t.Fatalf("HeapMemoryUsage.used = %v", heap["used"])
	}
	gcs, _ := res[1].Value.(map[string]any)
	if res[1].Err != nil || len(gcs) == 0 {
		t.Fatalf("pattern read: %v %v", res[1].Err, res[1].Value)
	}
	if th, _ := res[2].Value.(map[string]any); res[2].Err != nil || th["ThreadCount"] == nil {
		t.Fatalf("all-attributes read: %v %v", res[2].Err, res[2].Value)
	}
	if res[3].Err == nil || res[4].Err == nil {
		t.Fatalf("a missing MBean or attribute must be an error: %v / %v", res[3].Err, res[4].Err)
	}
}
