# Contributing

Setup: Go (version in `go.mod`), then `go vet ./... && go test -race -cover ./...`. Layout: `internal/config` (load and validate), `internal/jolokia` (HTTP client), `internal/collect` (Jolokia results to metrics), `internal/output` (graphite, prometheus, stdout), `internal/app` (poll loop). To add an output, implement `output.Output`, register it in `output.New` and in `config` validation, and add a test. Releases: see `RELEASING.md` in the repository. Report vulnerabilities privately: see [Security](Security).
