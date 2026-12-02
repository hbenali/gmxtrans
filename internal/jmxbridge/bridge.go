// Package jmxbridge reads JMX natively (RMI, JMXMP) through a small Java
// helper that gmxtrans supervises. The helper is JmxBridge.java, embedded in
// the binary and started with `java JmxBridge.java` (JDK 11+); Go and Java
// exchange one request per line over stdin/stdout.
package jmxbridge

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hbenali/gmxtrans/internal/jolokia"
)

//go:embed JmxBridge.java
var source []byte

// maxLine bounds one response line, like the Jolokia response limit.
const maxLine = 32 << 20

// Options configure how the helper JVM is started.
type Options struct {
	Java       string   // java executable; default "java"
	Classpath  []string // extra jars, e.g. jmxremote_optional.jar for JMXMP
	JVMOptions []string // appended after jvmFlags, so they can override them
}

// jvmFlags: bound every network wait so a dead target cannot hang a thread
// forever, and restrict what a (possibly hostile) JMX server may make the
// helper deserialize to what JMX itself needs.
var jvmFlags = []string{
	"-Xshare:auto",
	"-Dsun.rmi.transport.tcp.handshakeTimeout=10000",
	"-Dsun.rmi.transport.tcp.responseTimeout=30000",
	"-Dsun.rmi.transport.connectionTimeout=10000",
	"-Djdk.serialFilter=java.lang.*;java.util.*;java.math.*;java.rmi.**;javax.management.**;javax.rmi.ssl.**;sun.rmi.**;javax.security.auth.**;java.security.**;javax.net.**;!*",
}

type reply struct {
	value json.RawMessage
	err   error
}

// Bridge owns the helper process; it is started on first use and restarted
// after a crash.
type Bridge struct {
	opts Options
	log  *slog.Logger

	mu   sync.Mutex
	proc *process
	next uint64
}

// New returns a Bridge; nothing is started until the first request.
func New(opts Options, log *slog.Logger) *Bridge {
	if opts.Java == "" {
		opts.Java = "java"
	}
	return &Bridge{opts: opts, log: log}
}

type process struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	dir     string
	wmu     sync.Mutex // serialises writes to stdin
	mu      sync.Mutex
	pending map[uint64]chan reply
	dead    bool
	done    chan struct{} // closed once the process has been reaped
}

func (b *Bridge) start() (*process, error) {
	dir, err := os.MkdirTemp("", "gmxtrans-jmx-")
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "JmxBridge.java")
	if err := os.WriteFile(file, source, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	args := append([]string{}, jvmFlags...)
	args = append(args, b.opts.JVMOptions...)
	if len(b.opts.Classpath) > 0 {
		args = append(args, "-cp", strings.Join(b.opts.Classpath, string(os.PathListSeparator)))
	}
	args = append(args, file)
	cmd := exec.Command(b.opts.Java, args...) // #nosec G204 -- the java path is the operator's own configuration
	cmd.WaitDelay = 2 * time.Second           // a killed helper must be reaped even if a child keeps the pipes open
	stdin, err := cmd.StdinPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("jmx bridge: cannot start %q (is a JDK 11+ installed?): %w", b.opts.Java, err)
	}
	p := &process{cmd: cmd, stdin: stdin, dir: dir, pending: map[uint64]chan reply{}, done: make(chan struct{})}
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			b.log.Warn("jmx bridge", "stderr", sc.Text())
		}
	}()
	go p.readLoop(stdout)
	return p, nil
}

func (p *process) readLoop(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		var m struct {
			ID    uint64          `json:"id"`
			Value json.RawMessage `json:"value"`
			Error string          `json:"error"`
		}
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			continue // not a protocol line
		}
		p.mu.Lock()
		ch := p.pending[m.ID]
		delete(p.pending, m.ID)
		p.mu.Unlock()
		if ch == nil {
			continue
		}
		if m.Error != "" {
			ch <- reply{err: errors.New(m.Error)}
		} else {
			ch <- reply{value: m.Value}
		}
	}
	err := sc.Err()
	if err == nil {
		err = errors.New("helper process exited")
	}
	p.fail(fmt.Errorf("jmx bridge: %w", err))
	_ = p.cmd.Wait() // the only Wait call: Close waits on done instead
	_ = os.RemoveAll(p.dir)
	close(p.done)
}

// fail marks the process dead and fails everything waiting on it.
func (p *process) fail(err error) {
	p.mu.Lock()
	p.dead = true
	for id, ch := range p.pending {
		ch <- reply{err: err}
		delete(p.pending, id)
	}
	p.mu.Unlock()
}

// get returns the live helper, starting (or restarting) it if needed.
func (b *Bridge) get() (*process, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.proc != nil {
		b.proc.mu.Lock()
		dead := b.proc.dead
		b.proc.mu.Unlock()
		if !dead {
			return b.proc, nil
		}
	}
	p, err := b.start()
	if err != nil {
		return nil, err
	}
	b.proc = p
	return p, nil
}

func enc(s string) string { return "x" + url.QueryEscape(s) }

// Read asks the helper for one MBean (or pattern) of the JMX service at target.
func (b *Bridge) read(ctx context.Context, target, user, pass, mbean string, attrs []string) (json.RawMessage, error) {
	p, err := b.get()
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.next++
	id := b.next
	b.mu.Unlock()

	ch := make(chan reply, 1)
	p.mu.Lock()
	if p.dead {
		p.mu.Unlock()
		return nil, errors.New("jmx bridge: helper process exited")
	}
	p.pending[id] = ch
	p.mu.Unlock()

	encAttrs := make([]string, len(attrs))
	for i, a := range attrs {
		encAttrs[i] = url.QueryEscape(a)
	}
	line := "READ " + strconv.FormatUint(id, 10) + " " + enc(target) + " " + enc(user) + " " + enc(pass) + " " + enc(mbean) + " x" + strings.Join(encAttrs, ",") + "\n"
	p.wmu.Lock()
	_, werr := io.WriteString(p.stdin, line)
	p.wmu.Unlock()
	if werr != nil {
		p.fail(fmt.Errorf("jmx bridge: %w", werr))
		return nil, werr
	}
	select {
	case r := <-ch:
		return r.value, r.err
	case <-ctx.Done():
		p.mu.Lock()
		delete(p.pending, id)
		p.mu.Unlock()
		return nil, ctx.Err()
	}
}

// Close stops the helper.
func (b *Bridge) Close() error {
	b.mu.Lock()
	p := b.proc
	b.proc = nil
	b.mu.Unlock()
	if p == nil {
		return nil
	}
	_ = p.stdin.Close() // the helper exits when stdin closes
	select {
	case <-p.done:
	case <-time.After(3 * time.Second):
		_ = p.cmd.Process.Kill()
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

// Target is a JMX service reachable through a Bridge; it satisfies the same
// Read contract as a Jolokia client.
type Target struct {
	Bridge     *Bridge
	URL        string
	User, Pass string
}

// Read runs all reads concurrently and returns one Result per Read, in order.
func (t *Target) Read(ctx context.Context, reads []jolokia.Read) ([]jolokia.Result, error) {
	out := make([]jolokia.Result, len(reads))
	var wg sync.WaitGroup
	for i, r := range reads {
		wg.Add(1)
		go func() {
			defer wg.Done()
			raw, err := t.Bridge.read(ctx, t.URL, t.User, t.Pass, r.MBean, r.Attr)
			if err != nil {
				out[i].Err = fmt.Errorf("jmx: %s: %w", r.MBean, err)
				return
			}
			if err := json.Unmarshal(raw, &out[i].Value); err != nil {
				out[i].Err = fmt.Errorf("jmx: %s: %w", r.MBean, err)
			}
		}()
	}
	wg.Wait()
	return out, nil
}
