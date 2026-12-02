# gmxtrans

A Go alternative to [jmxtrans](https://github.com/jmxtrans/jmxtrans): poll JMX MBeans on a schedule and ship the numbers to Graphite, Prometheus or stdout. One static binary (about 10 MB), no JVM, standard library only.

## How it talks to JMX

Native JMX uses Java RMI, which has no practical Go implementation. gmxtrans reads JMX through [Jolokia](https://jolokia.org), which exposes MBeans as JSON over HTTP. Attach the Jolokia JVM agent to the application you want to watch (or deploy the Jolokia WAR); gmxtrans needs only its URL. All queries of a server go out in **one bulk request** per poll.

```sh
java -javaagent:jolokia-agent-jvm-<version>-javaagent.jar=port=8778,host=127.0.0.1 -jar app.jar
```

Jolokia exposes a lot. Bind it to loopback or a private network and protect it (Jolokia's own `user`/`password` options plus gmxtrans `username`/`passwordEnv`).

## Quick start

```sh
go install github.com/hbenali/gmxtrans/cmd/gmxtrans@latest
gmxtrans -config examples/tomcat.json -check   # validate
gmxtrans -config examples/tomcat.json -once    # poll once, then exit (non-zero if anything failed)
gmxtrans -config examples/tomcat.json          # run until SIGINT/SIGTERM
```

Or use the container image: `docker run -v $PWD/gmxtrans.json:/gmxtrans.json:ro ghcr.io/hbenali/gmxtrans -config /gmxtrans.json`.

## Configuration

JSON, close to jmxtrans' shape. Unknown fields are rejected, so typos fail loudly. Durations are `"30s"` strings or numbers of seconds.

| Field | Meaning |
| --- | --- |
| `interval` | default poll period (default `60s`) |
| `servers[].name` | used in metric names (non `[A-Za-z0-9_-]` characters become `_`) |
| `servers[].url` | Jolokia URL, `http` or `https` |
| `servers[].username`, `password` / `passwordEnv` | HTTP basic auth; prefer `passwordEnv` so the secret stays out of the file |
| `servers[].interval`, `timeout` | per-server period and request timeout (default `10s`) |
| `servers[].outputs` | output names to use; default all |
| `queries[].obj` | MBean name or pattern (`*`, `?`) |
| `queries[].attr` | attributes to read; empty = all |
| `queries[].keys` | for composite attributes (`HeapMemoryUsage`), keep only these keys |
| `queries[].resultAlias` | replaces the JMX domain in the metric name |
| `queries[].typeNames` | MBean properties whose values are appended to the name (essential for patterns); empty = all properties |
| `outputs[].type` | `graphite`, `prometheus` or `stdout` |
| `outputs[].name` | defaults to the type; needed to have two outputs of one type |

Metric name: `<prefix>.<server>.<alias-or-domain>.<typeName values>.<attribute>[.<key>]`, for example `servers.tomcat1.memory.HeapMemoryUsage.used`. Numbers and booleans (as 0/1) are exported; strings and nulls are skipped.

### Outputs

- **graphite**: `address` (`host:port`), optional `prefix`, `timeout`. Plaintext protocol, one short TCP connection per poll.
- **prometheus**: `listen` (`:9101`), optional `prefix`, `ttl` (default `5m`). Serves `/metrics`; every series is a gauge labelled `server`. A series not refreshed within `ttl` disappears instead of reporting a stale value. No TLS or auth on the listener: bind it to a trusted interface.
- **stdout**: Graphite-format lines, to try a configuration.

## Differences from jmxtrans

- Reads through Jolokia, not RMI/JMXMP: no direct `service:jmx:rmi` URLs.
- Outputs: Graphite, Prometheus, stdout. No Ganglia, StatsD, InfluxDB, Kafka, etc. yet.
- No directory of JSON files, no Groovy/`typeNames` regex substitution, no query-level `outputWriters`; use `servers[].outputs`.

## Development

```sh
go vet ./... && go test -race -cover ./...
```

See `CONTRIBUTING.md`, `SECURITY.md` and `RELEASING.md`.

## License

MIT, see `LICENSE`.
