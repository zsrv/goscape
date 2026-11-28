// Driver runs the pinned RuneScriptCompiler.jar's own main() many times in one
// JVM, so that a batch of sources does not pay the JVM's start once per source.
//
//	java -cp <classes> Driver <RuneScriptCompiler.jar>      (cwd: the directory of neptune.toml)
//
// For every line read from stdin it calls the jar's Main-Class main() with no
// arguments — what `java -jar RuneScriptCompiler.jar` does — and answers on
// stdout with one header line, `<status> <n>`, followed by n bytes: everything
// the compiler printed to System.out and System.err meanwhile. status is the
// exit status the process would have ended with: 0 when main() returned, the
// argument of System.exit when it was called, and `throw` when main() ended
// with an exception; the printed bytes then end with the lines the JVM prints
// for an uncaught exception (`Exception in thread "main" …` and the trace).
//
// The jar is loaded by a class loader of its own that changes one thing in
// its classes: a call of java.lang.System.exit(int) becomes a call of
// Driver.exit(int), which throws. Only the constant pool entry that names the
// method's class is rewritten; no instruction changes.
//
// What is NOT the same as a fresh JVM per source: the jar's class loader is
// this driver's (named `app`, and printed without its identity hash, so that
// a message naming it reads as in a `java -jar` run), static state of the jar's
// classes lives on from one compile to the next, and the depth at which a
// deeply nested source overflows the stack depends on what the JIT has
// compiled. The runner therefore confirms every difference it reports with a
// fresh `java -jar` run (see README.md).
import java.io.ByteArrayOutputStream;
import java.io.BufferedReader;
import java.io.DataInputStream;
import java.io.ByteArrayInputStream;
import java.io.FileDescriptor;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.io.PrintStream;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.Paths;
import java.util.jar.JarFile;

public final class Driver {
    /** Thrown in place of System.exit(status). */
    public static final class Exit extends Error {
        public final int status;

        Exit(int status) {
            super("exit " + status, null, false, false);
            this.status = status;
        }
    }

    /** The jar's classes call this where they called System.exit. */
    public static void exit(int status) {
        throw new Exit(status);
    }

    /** Loads the jar's classes itself (never the parent's copy), with System.exit redirected. */
    static final class JarLoader extends URLClassLoader {
        JarLoader(URL jar) {
            super("app", new URL[] {jar}, Driver.class.getClassLoader());
        }

        @Override
        protected Class<?> loadClass(String name, boolean resolve) throws ClassNotFoundException {
            synchronized (getClassLoadingLock(name)) {
                Class<?> c = findLoadedClass(name);
                if (c == null && !name.equals("Driver") && !name.startsWith("Driver$")) {
                    try (InputStream in = getResourceAsStream(name.replace('.', '/') + ".class")) {
                        URL at = findResource(name.replace('.', '/') + ".class");
                        if (at != null && in != null) {
                            byte[] b = redirectExit(in.readAllBytes());
                            int dot = name.lastIndexOf('.');
                            if (dot > 0 && getDefinedPackage(name.substring(0, dot)) == null) {
                                definePackage(name.substring(0, dot), null, null, null, null, null, null, null);
                            }
                            c = defineClass(name, b, 0, b.length);
                        }
                    } catch (java.io.IOException e) {
                        throw new ClassNotFoundException(name, e);
                    }
                }
                if (c == null) {
                    return super.loadClass(name, resolve);
                }
                if (resolve) {
                    resolveClass(c);
                }
                return c;
            }
        }
    }

    /**
     * Returns the class file with every Methodref java/lang/System.exit:(I)V
     * pointed at Driver.exit:(I)V instead: two entries (Utf8 "Driver", Class)
     * are appended to the constant pool and the Methodref's class index is set
     * to the new Class entry.
     */
    static byte[] redirectExit(byte[] b) throws java.io.IOException {
        DataInputStream in = new DataInputStream(new ByteArrayInputStream(b));
        in.skipBytes(8);
        int count = in.readUnsignedShort();
        int[] tag = new int[count], at = new int[count], x = new int[count], y = new int[count];
        String[] utf = new String[count];
        int pos = 10;
        for (int i = 1; i < count; i++) {
            at[i] = pos;
            tag[i] = b[pos] & 0xff;
            switch (tag[i]) {
                case 1: {
                    int n = ((b[pos + 1] & 0xff) << 8) | (b[pos + 2] & 0xff);
                    utf[i] = new String(b, pos + 3, n, StandardCharsets.ISO_8859_1);
                    pos += 3 + n;
                    break;
                }
                case 3: case 4: pos += 5; break;
                case 5: case 6: pos += 9; i++; break;
                case 7: case 8: case 16: case 19: case 20:
                    x[i] = u2(b, pos + 1); pos += 3; break;
                case 9: case 10: case 11: case 12: case 17: case 18:
                    x[i] = u2(b, pos + 1); y[i] = u2(b, pos + 3); pos += 5; break;
                case 15: pos += 4; break;
                default: throw new java.io.IOException("constant pool tag " + tag[i]);
            }
        }
        int poolEnd = pos;
        int target = -1;
        for (int i = 1; i < count; i++) {
            if (tag[i] == 10 && tag[x[i]] == 7 && "java/lang/System".equals(utf[x[x[i]]])
                    && "exit".equals(utf[x[y[i]]]) && "(I)V".equals(utf[y[y[i]]])) {
                target = i;
            }
        }
        if (target < 0) {
            return b;
        }
        byte[] name = "Driver".getBytes(StandardCharsets.ISO_8859_1);
        ByteArrayOutputStream out = new ByteArrayOutputStream(b.length + 16);
        out.write(b, 0, 8);
        out.write((count + 2) >> 8); out.write(count + 2);
        byte[] pool = java.util.Arrays.copyOfRange(b, 10, poolEnd);
        int ci = at[target] - 10 + 1;
        pool[ci] = (byte) ((count + 1) >> 8); pool[ci + 1] = (byte) (count + 1);
        out.write(pool);
        out.write(1); out.write(0); out.write(name.length); out.write(name); // #count: Utf8 Driver
        out.write(7); out.write(count >> 8); out.write(count);                  // #count+1: Class #count
        out.write(b, poolEnd, b.length - poolEnd);
        return out.toByteArray();
    }

    static int u2(byte[] b, int p) {
        return ((b[p] & 0xff) << 8) | (b[p + 1] & 0xff);
    }

    public static void main(String[] args) throws Exception {
        String jarPath = args[0];
        String mainName;
        try (JarFile jf = new JarFile(jarPath)) {
            mainName = jf.getManifest().getMainAttributes().getValue("Main-Class");
        }
        // what the compiler prints is encoded as the JVM would encode its stdout
        String enc = System.getProperty("stdout.encoding");
        Charset cs = enc != null ? Charset.forName(enc) : Charset.defaultCharset();
        OutputStream reply = new FileOutputStream(FileDescriptor.out);
        JarLoader loader = new JarLoader(Paths.get(jarPath).toUri().toURL());
        Thread.currentThread().setContextClassLoader(loader);
        Method main = Class.forName(mainName, true, loader).getMethod("main", String[].class);

        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        while (in.readLine() != null) {
            ByteArrayOutputStream printed = new ByteArrayOutputStream();
            PrintStream ps = new PrintStream(printed, true, cs);
            System.setOut(ps);
            System.setErr(ps);
            String status = "0";
            try {
                main.invoke(null, (Object) new String[0]);
            } catch (InvocationTargetException e) {
                Throwable t = e.getCause();
                if (t instanceof Exit) {
                    status = Integer.toString(((Exit) t).status);
                } else {
                    status = "throw";
                    ps.print("Exception in thread \"main\" ");
                    t.printStackTrace(ps);
                }
            }
            ps.flush();
            // the JVM names a class's loader in some messages (ClassCastException):
            // the jar's loader here is named as the one of a `java -jar` run is
            byte[] body = printed.toString(cs).replaceAll("loader 'app' @[0-9a-f]+", "loader 'app'").getBytes(cs);
            reply.write((status + " " + body.length + "\n").getBytes(StandardCharsets.US_ASCII));
            reply.write(body);
            reply.flush();
        }
    }
}
