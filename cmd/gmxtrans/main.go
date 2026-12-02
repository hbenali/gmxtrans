// Command gmxtrans polls JMX (through Jolokia) and ships metrics to Graphite,
// Prometheus or stdout: a Go take on jmxtrans.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/hbenali/gmxtrans/internal/app"
	"github.com/hbenali/gmxtrans/internal/config"
)

// Set by -ldflags -X.
var version, commit string

func main() { os.Exit(run()) }

func run() int {
	cfgPath := flag.String("config", "gmxtrans.json", "path to the JSON configuration")
	once := flag.Bool("once", false, "poll every server once, write, and exit (non-zero if anything failed)")
	check := flag.Bool("check", false, "validate the configuration and exit")
	verbose := flag.Bool("v", false, "debug logging")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		v := version
		if v == "" {
			v = "dev"
		}
		fmt.Printf("gmxtrans %s (%s)\n", v, commit)
		return 0
	}
	lvl := slog.LevelInfo
	if *verbose {
		lvl = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Error("cannot load configuration", "err", err)
		return 2
	}
	if *check {
		fmt.Printf("%s: OK (%d servers, %d outputs)\n", *cfgPath, len(cfg.Servers), len(cfg.Outputs))
		return 0
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, cfg, log, os.Stdout, *once); err != nil {
		log.Error("run failed", "err", err)
		return 1
	}
	return 0
}
