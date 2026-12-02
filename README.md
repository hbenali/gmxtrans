# gmxtrans

A Go alternative to [jmxtrans](https://github.com/jmxtrans/jmxtrans): poll JMX MBeans on a schedule and ship the numbers to Graphite, StatsD, InfluxDB, Ganglia, Kafka, Prometheus or stdout. One static binary (about 10 MB), no JVM, standard library only.

## How it talks to JMX

Native JMX uses Java RMI, which has no practical Go implementation. By default gmxtrans reads JMX through [Jolokia](https://jolokia.org), which exposes MBeans as JSON over HTTP. Attach the Jolokia JVM agent to the application you want to watch (or deploy the Jolokia WAR); gmxtrans needs only its URL. All queries of a server go out in **one bulk request** per poll.

```sh
java -javaagent:jolokia-agent-jvm-<version>-javaagent.jar=port=8778,host=127.0.0.1 -jar app.jar
```

Jolokia exposes a lot. Bind it to loopback or a private network and protect it (Jolokia's own `user`/`password` options plus gmxtrans `username`/`passwordEnv`).

### Native JMX (RMI, JMXMP) through a Java helper

For targets that only expose classic remote JMX (`-Dcom.sun.management.jmxremote.port=...`), set `jmxUrl` instead of `url`:

```json
{
  "jmxBridge": { "java": "java" },
  "servers": [{
    "name": "app1",
    "jmxUrl": "service:jmx:rmi:///jndi/rmi://app1:9999/jmxrmi",
    "username": "monitor", "passwordEnv": "JMX_PASSWORD",
    "queries": [{ "obj": "java.lang:type=Memory", "attr": ["HeapMemoryUsage"] }]
  }],
  "outputs": [{ "type": "stdout" }]
}
```

gmxtrans embeds a small Java program (`internal/jmxbridge/JmxBridge.java`, JDK classes only, no jar to trust) and starts it with `java JmxBridge.java` the first time a server needs it. One helper JVM serves all native servers, connections are reused, and the helper is restarted if it dies. Queries, patterns, `keys`, `typeNames` and every output behave exactly as with Jolokia.

- **Needs a JDK 11+ on the machine running gmxtrans** (`jmxBridge.java` points to the executable). The static binary and the distroless image do not contain one; use a base image with a JDK for this mode.
- **JMXMP** (`service:jmx:jmxmp://host:port`) additionally needs the optional `jmxremote_optional.jar` (OpenDMK) listed in `jmxBridge.classpath`. This path is implemented but not tested.
- **Security:** RMI deserializes objects sent by the server. Only point gmxtrans at JMX services you trust. The helper restricts deserialization to the classes JMX needs (`-Djdk.serialFilter`) and bounds network waits; `jmxBridge.jvmOptions` can override these flags. Use RMI over SSL or a private network, and a read-only JMX role.
- Failures show up as `query failed ... jmx: ...` (for example `SecurityException: Authentication failed!`).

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
| `outputs[].type` | `graphite`, `statsd`, `influxdb`, `ganglia`, `kafka`, `prometheus` or `stdout` |
| `outputs[].name` | defaults to the type; needed to have two outputs of one type |

Metric name: `<prefix>.<server>.<alias-or-domain>.<typeName values>.<attribute>[.<key>]`, for example `servers.tomcat1.memory.HeapMemoryUsage.used`. Numbers and booleans (as 0/1) are exported; strings and nulls are skipped.

### Outputs

- **graphite**: `address` (`host:port`), optional `prefix`, `timeout`. Plaintext protocol, one short TCP connection per poll.
- **prometheus**: `listen` (`:9101`), optional `prefix`, `ttl` (default `5m`). Serves `/metrics`; every series is a gauge labelled `server`. A series not refreshed within `ttl` disappears instead of reporting a stale value. No TLS or auth on the listener: bind it to a trusted interface.
- **statsd**: `address` (UDP `host:port`), optional `prefix`. Every metric is a gauge (`path:value|g`), packed into datagrams under 1400 bytes. UDP is fire and forget, so delivery is not confirmed.
- **influxdb**: `url` plus either `bucket` (+ `org`, `token`/`tokenEnv`) for InfluxDB 2, or `database` (+ `username`, `password`/`passwordEnv`) for 1.x. Line protocol with a `server` tag; the metric name is the measurement and the field is `value`, or set `measurement` to use one measurement with one field per metric.
- **ganglia**: `address` (gmond UDP `host:port`), optional `prefix`. Sends gmetric metadata and value packets with the server name as the spoofed host.
- **kafka**: `brokers`, `topic` (must exist; topics are not auto-created), optional `prefix`. One JSON record per metric, `{"server","name","value","time"}`, keyed by server; the write waits for the broker's acknowledgement.
- **stdout**: Graphite-format lines, to try a configuration.

`prometheus` is pull based, so it is only useful in the default long-running mode, not with `-once`.

## Differences from jmxtrans

- Jolokia is the default transport; RMI and JMXMP go through the Java helper described above, so they need a JDK.
- No directory of JSON files, no Groovy/`typeNames` regex substitution, no query-level `outputWriters`; use `servers[].outputs`.

## Development

```sh
go vet ./... && go test -race -cover ./...
```

See `CONTRIBUTING.md`, `SECURITY.md` and `RELEASING.md`.

## License

MIT, see `LICENSE`.
