# Troubleshooting

- **`poll failed ... HTTP 401/403`**: wrong `username`/`password`, or the Jolokia agent restricts the client address.
- **`query failed ... InstanceNotFoundException`**: the MBean name is wrong or not registered yet; check with `curl <url>/list`. The other queries still report.
- **`poll failed ... connection refused`**: the Jolokia agent is not attached or listens on another host/port.
- **`jmx bridge: cannot start "java"`**: native JMX (`jmxUrl`) needs a JDK 11+; set `jmxBridge.java` or install one. The distroless image has none.
- **`jmx: ... SecurityException: Authentication failed!`**: wrong credentials for the JMX service, or its password/access files are misconfigured.
- **A pattern query yields one metric name**: add `typeNames` (for example `["name"]`) so each matching MBean gets its own path.
- **Nothing for an attribute**: only numbers and booleans are exported; strings are skipped. Use `-once -v` to see what is collected.
