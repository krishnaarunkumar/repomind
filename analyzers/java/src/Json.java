import java.util.Collection;

/** The little JSON that the protocol needs. */
final class Json {
    private final StringBuilder out = new StringBuilder();

    /** Reads "path" and "content" from a flat object of strings. */
    static String[] request(String line) {
        String[] result = {"", ""};
        int[] at = {0};
        while (true) {
            int quote = line.indexOf('"', at[0]);
            if (quote < 0) return result;
            at[0] = quote;
            String key = string(line, at);
            at[0] = line.indexOf('"', at[0]);
            if (at[0] < 0) throw new IllegalArgumentException("malformed request");
            String value = string(line, at);
            if (key.equals("path")) result[0] = value;
            if (key.equals("content")) result[1] = value;
        }
    }

    private static String string(String s, int[] at) {
        StringBuilder b = new StringBuilder();
        int i = at[0] + 1;
        for (; s.charAt(i) != '"'; i++) {
            char c = s.charAt(i);
            if (c != '\\') {
                b.append(c);
                continue;
            }
            switch (c = s.charAt(++i)) {
                case 'n' -> b.append('\n');
                case 't' -> b.append('\t');
                case 'r' -> b.append('\r');
                case 'b' -> b.append('\b');
                case 'f' -> b.append('\f');
                case 'u' -> {
                    b.append((char) Integer.parseInt(s.substring(i + 1, i + 5), 16));
                    i += 4;
                }
                default -> b.append(c);
            }
        }
        at[0] = i + 1;
        return b.toString();
    }

    private void comma() {
        if (out.length() > 0 && "{[:".indexOf(out.charAt(out.length() - 1)) < 0) out.append(',');
    }

    Json open(char c) {
        comma();
        out.append(c);
        return this;
    }

    Json close(char c) {
        out.append(c);
        return this;
    }

    Json key(String name) {
        comma();
        text(name);
        out.append(':');
        return this;
    }

    Json put(String name, String value) {
        key(name).text(value);
        return this;
    }

    Json put(String name, long value) {
        key(name).out.append(value);
        return this;
    }

    Json put(String name, boolean value) {
        key(name).out.append(value);
        return this;
    }

    Json put(String name, Collection<String> values) {
        key(name).open('[');
        for (String v : values) {
            comma();
            text(v);
        }
        return close(']');
    }

    Json raw(Json other) {
        comma();
        out.append(other.out);
        return this;
    }

    /** Adds a value after key(). */
    Json attach(Json value) {
        out.append(value.out);
        return this;
    }

    /** Adds fields that were written without braces. */
    Json merge(Json fields) {
        comma();
        out.append(fields.out);
        return this;
    }

    private void text(String s) {
        out.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') out.append('\\').append(c);
            else if (c < 0x20 || Character.isSurrogate(c) || c == 0x2028 || c == 0x2029) out.append(String.format("\\u%04x", (int) c));
            else out.append(c);
        }
        out.append('"');
    }

    @Override public String toString() {
        return out.toString();
    }
}
