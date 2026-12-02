# Security

Jolokia can read and often write every MBean of a JVM, so keep it on loopback or a private network and require authentication. Give gmxtrans a read-only Jolokia account and pass its password with `passwordEnv`, not in the file. Use `https` URLs across untrusted networks: basic auth over plain `http` is readable on the wire. The Prometheus output has no TLS or auth; bind `listen` to a trusted interface. The container runs as a non-root user. Report vulnerabilities as described in [`SECURITY.md`](https://github.com/hbenali/gmxtrans/blob/HEAD/SECURITY.md).
