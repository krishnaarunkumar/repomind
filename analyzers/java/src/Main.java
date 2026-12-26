import java.io.BufferedReader;
import java.io.FileDescriptor;
import java.io.FileOutputStream;
import java.io.InputStreamReader;
import java.io.PrintStream;
import java.nio.charset.StandardCharsets;

/** Answers each request line with one line of JSON. */
public final class Main {
    public static void main(String[] args) throws Exception {
        PrintStream out = new PrintStream(new FileOutputStream(FileDescriptor.out), false, StandardCharsets.UTF_8);
        System.setOut(System.err); // Nothing else may write into the answers.
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        for (String line; (line = in.readLine()) != null; ) {
            Json answer = new Json();
            try {
                String[] request = Json.request(line);
                answer = new Analyzer(request[0], request[1]).run();
            } catch (Exception | StackOverflowError e) {
                String text = e.getMessage() == null ? e.toString() : e.getMessage();
                answer = new Json().open('{').put("error", text.substring(0, Math.min(500, text.length()))).close('}');
            }
            out.print(answer);
            out.print('\n');
            out.flush();
        }
    }
}
