// Package app wires config, collection and outputs together.
package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/hbenali/gmxtrans/internal/collect"
	"github.com/hbenali/gmxtrans/internal/config"
	"github.com/hbenali/gmxtrans/internal/jmxbridge"
	"github.com/hbenali/gmxtrans/internal/jolokia"
	"github.com/hbenali/gmxtrans/internal/output"
)

// Run polls every server until ctx is cancelled (or exactly once when once is
// true). With once it returns an error if any server failed.
func Run(ctx context.Context, cfg *config.Config, log *slog.Logger, stdout io.Writer, once bool) error {
	outs := map[string]output.Output{}
	for _, oc := range cfg.Outputs {
		o, err := output.New(oc, stdout)
		if err != nil {
			closeAll(outs)
			return err
		}
		outs[oc.Name] = o
	}
	defer closeAll(outs)

	var bridge *jmxbridge.Bridge // started lazily, only if a server uses jmxUrl
	defer func() {
		if bridge != nil {
			_ = bridge.Close()
		}
	}()

	var failed bool
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, srv := range cfg.Servers {
		targets := pick(outs, srv.Outputs)
		var cl collect.Reader
		if srv.JMXURL != "" {
			if bridge == nil {
				bridge = jmxbridge.New(jmxbridge.Options{Java: cfg.JMXBridge.Java, Classpath: cfg.JMXBridge.Classpath, JVMOptions: cfg.JMXBridge.JVMOptions}, log)
			}
			cl = &jmxbridge.Target{Bridge: bridge, URL: srv.JMXURL, User: srv.Username, Pass: srv.Password}
		} else {
			cl = jolokia.New(srv.URL, srv.Username, srv.Password, srv.Timeout.Duration)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok := poll(ctx, log, cl, srv, targets)
			if once {
				if !ok {
					mu.Lock()
					failed = true
					mu.Unlock()
				}
				return
			}
			t := time.NewTicker(srv.Interval.Duration)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					poll(ctx, log, cl, srv, targets)
				}
			}
		}()
	}
	wg.Wait()
	if failed {
		return errors.New("one or more servers failed")
	}
	return nil
}

func poll(ctx context.Context, log *slog.Logger, cl collect.Reader, srv config.Server, outs []output.Output) bool {
	// The server timeout bounds the Jolokia request only. Outputs enforce
	// their own timeouts, so a slow read cannot starve the writes.
	cctx, cancel := context.WithTimeout(ctx, srv.Timeout.Duration)
	defer cancel()
	ms, errs, err := collect.Collect(cctx, cl, srv, time.Now())
	ok := true
	if err != nil {
		log.Error("poll failed", "server", srv.Name, "err", err)
		return false
	}
	for _, e := range errs {
		log.Warn("query failed", "server", srv.Name, "err", e)
		ok = false
	}
	for _, o := range outs {
		if err := o.Write(ctx, ms); err != nil {
			log.Error("write failed", "server", srv.Name, "output", o.Name(), "err", err)
			ok = false
		}
	}
	log.Debug("polled", "server", srv.Name, "metrics", len(ms))
	return ok
}

func pick(all map[string]output.Output, names []string) []output.Output {
	var r []output.Output
	if len(names) == 0 {
		for _, o := range all {
			r = append(r, o)
		}
		return r
	}
	for _, n := range names {
		r = append(r, all[n])
	}
	return r
}

func closeAll(m map[string]output.Output) {
	for _, o := range m {
		_ = o.Close()
	}
}
