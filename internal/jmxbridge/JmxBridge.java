// JmxBridge: the Java half of gmxtrans' native JMX support (RMI, and JMXMP when
// the optional jmxremote_optional jar is on the classpath).
//
// gmxtrans starts it with `java JmxBridge.java` and talks to it over
// stdin/stdout, one request per line. It uses only the JDK.
//
// Request  : READ <id> x<url> x<user> x<password> x<mbean> x<attr>,<attr>...
//            every field is "x" + URL-encoded text; the attribute list is
//            "x" + comma-joined URL-encoded names ("x" alone = all attributes).
// Response : {"id":<id>,"value":<json>}  or  {"id":<id>,"error":"<text>"}
//
// The value has the same shape Jolokia returns: attribute -> value for one
// MBean, MBean name -> (attribute -> value) for a pattern.
import java.io.BufferedReader;
import java.io.FileDescriptor;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.PrintStream;
import java.lang.reflect.Array;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collection;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.Set;
import java.util.TreeMap;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import javax.management.MBeanAttributeInfo;
import javax.management.MBeanServerConnection;
import javax.management.ObjectName;
import javax.management.openmbean.CompositeData;
import javax.management.openmbean.TabularData;
import javax.management.remote.JMXConnector;
import javax.management.remote.JMXConnectorFactory;
import javax.management.remote.JMXServiceURL;

public class JmxBridge {
    private static final int MAX_DEPTH = 16;
    private static final Map<String, JMXConnector> CONNECTIONS = new HashMap<>();
    private static PrintStream protocol;

    public static void main(String[] args) throws Exception {
        protocol = new PrintStream(new FileOutputStream(FileDescriptor.out), false, "UTF-8");
        System.setOut(System.err); // a stray println must never corrupt the protocol stream
        ExecutorService pool = Executors.newCachedThreadPool(r -> {
            Thread t = new Thread(r, "jmx-read");
            t.setDaemon(true);
            return t;
        });
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        String line;
        while ((line = in.readLine()) != null) {
            final String l = line;
            pool.submit(() -> handle(l));
        }
        System.exit(0); // gmxtrans closed our stdin
    }

    private static void handle(String line) {
        long id = -1;
        try {
            String[] p = line.split(" ", -1);
            if (p.length != 7 || !p[0].equals("READ")) {
                throw new IllegalArgumentException("bad request");
            }
            id = Long.parseLong(p[1]);
            String url = field(p[2]), user = field(p[3]), pass = field(p[4]), mbean = field(p[5]);
            List<String> attrs = new ArrayList<>();
            String rawAttrs = p[6].substring(1);
            if (!rawAttrs.isEmpty()) {
                for (String a : rawAttrs.split(",", -1)) {
                    attrs.add(URLDecoder.decode(a, StandardCharsets.UTF_8));
                }
            }
            Object value;
            try {
                value = read(connect(url, user, pass), mbean, attrs);
            } catch (IOException e) { // stale connection: reconnect once
                drop(url, user);
                value = read(connect(url, user, pass), mbean, attrs);
            }
            StringBuilder sb = new StringBuilder("{\"id\":").append(id).append(",\"value\":");
            json(sb, value, 0);
            send(sb.append('}').toString());
        } catch (Throwable t) {
            StringBuilder sb = new StringBuilder("{\"id\":").append(id).append(",\"error\":");
            quote(sb, t.getClass().getSimpleName() + ": " + t.getMessage());
            send(sb.append('}').toString());
        }
    }

    private static String field(String s) {
        if (s.isEmpty() || s.charAt(0) != 'x') {
            throw new IllegalArgumentException("bad field");
        }
        return URLDecoder.decode(s.substring(1), StandardCharsets.UTF_8);
    }

    private static void send(String line) {
        synchronized (protocol) {
            protocol.print(line);
            protocol.print('\n');
            protocol.flush();
        }
    }

    private static JMXConnector connect(String url, String user, String pass) throws IOException {
        String key = url + '\0' + user;
        synchronized (CONNECTIONS) {
            JMXConnector c = CONNECTIONS.get(key);
            if (c != null) {
                return c;
            }
        }
        Map<String, Object> env = new HashMap<>();
        if (!user.isEmpty()) {
            env.put(JMXConnector.CREDENTIALS, new String[] {user, pass});
        }
        JMXConnector c = JMXConnectorFactory.connect(new JMXServiceURL(url), env);
        synchronized (CONNECTIONS) {
            JMXConnector prev = CONNECTIONS.putIfAbsent(key, c);
            if (prev != null) {
                try { c.close(); } catch (IOException ignored) { }
                return prev;
            }
        }
        return c;
    }

    private static void drop(String url, String user) {
        JMXConnector c;
        synchronized (CONNECTIONS) {
            c = CONNECTIONS.remove(url + '\0' + user);
        }
        if (c != null) {
            try { c.close(); } catch (IOException ignored) { }
        }
    }

    private static Object read(JMXConnector connector, String mbean, List<String> attrs) throws Exception {
        MBeanServerConnection c = connector.getMBeanServerConnection();
        ObjectName pattern = new ObjectName(mbean);
        if (!pattern.isPattern()) {
            return attributes(c, pattern, attrs);
        }
        Map<String, Object> result = new TreeMap<>();
        Set<ObjectName> names = c.queryNames(pattern, null);
        for (ObjectName n : names) {
            result.put(n.toString(), attributes(c, n, attrs));
        }
        return result;
    }

    private static Map<String, Object> attributes(MBeanServerConnection c, ObjectName n, List<String> attrs) throws Exception {
        Map<String, Object> m = new TreeMap<>();
        if (attrs.isEmpty()) { // all readable attributes; an unreadable one is skipped
            for (MBeanAttributeInfo info : c.getMBeanInfo(n).getAttributes()) {
                if (!info.isReadable()) {
                    continue;
                }
                try {
                    m.put(info.getName(), c.getAttribute(n, info.getName()));
                } catch (Exception skipped) {
                    // some attributes throw on read; they are not metrics anyway
                }
            }
            return m;
        }
        for (String a : attrs) { // a named attribute that does not exist is an error, as in Jolokia
            m.put(a, c.getAttribute(n, a));
        }
        return m;
    }

    private static void json(StringBuilder sb, Object v, int depth) {
        if (v == null) {
            sb.append("null");
        } else if (depth > MAX_DEPTH) {
            sb.append("null");
        } else if (v instanceof Boolean) {
            sb.append(v);
        } else if (v instanceof Number) {
            double d = ((Number) v).doubleValue();
            if (Double.isNaN(d) || Double.isInfinite(d)) {
                sb.append("null");
            } else {
                sb.append(v instanceof Double || v instanceof Float ? Double.toString(d) : v.toString());
            }
        } else if (v instanceof CharSequence || v instanceof Character || v instanceof ObjectName) {
            quote(sb, v.toString());
        } else if (v instanceof CompositeData) {
            CompositeData cd = (CompositeData) v;
            Map<String, Object> m = new TreeMap<>();
            for (String k : cd.getCompositeType().keySet()) {
                m.put(k, cd.get(k));
            }
            json(sb, m, depth + 1);
        } else if (v instanceof TabularData) {
            TabularData td = (TabularData) v;
            Map<String, Object> m = new TreeMap<>();
            for (Object row : td.values()) {
                CompositeData cd = (CompositeData) row;
                StringBuilder key = new StringBuilder();
                for (Object part : td.calculateIndex(cd)) {
                    if (key.length() > 0) {
                        key.append(',');
                    }
                    key.append(part);
                }
                m.put(key.toString(), cd);
            }
            json(sb, m, depth + 1);
        } else if (v instanceof Map) {
            sb.append('{');
            boolean first = true;
            for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                if (!first) {
                    sb.append(',');
                }
                first = false;
                quote(sb, String.valueOf(e.getKey()));
                sb.append(':');
                json(sb, e.getValue(), depth + 1);
            }
            sb.append('}');
        } else if (v instanceof Collection) {
            list(sb, ((Collection<?>) v).toArray(), depth);
        } else if (v.getClass().isArray()) {
            int n = Array.getLength(v);
            Object[] items = new Object[n];
            for (int i = 0; i < n; i++) {
                items[i] = Array.get(v, i);
            }
            list(sb, items, depth);
        } else {
            quote(sb, v.toString());
        }
    }

    private static void list(StringBuilder sb, Object[] items, int depth) {
        sb.append('[');
        for (int i = 0; i < items.length; i++) {
            if (i > 0) {
                sb.append(',');
            }
            json(sb, items[i], depth + 1);
        }
        sb.append(']');
    }

    private static void quote(StringBuilder sb, String s) {
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            switch (ch) {
                case '"': sb.append("\\\""); break;
                case '\\': sb.append("\\\\"); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (ch < 0x20 || ch == 0x2028 || ch == 0x2029) {
                        sb.append(String.format("\\u%04x", (int) ch));
                    } else {
                        sb.append(ch);
                    }
            }
        }
        sb.append('"');
    }
}
