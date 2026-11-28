// DumpCompiler <RuneScriptCompiler.jar> <symbols dir> — print what the jar's
// ServerScriptCompiler knows after setup(): every type name with its
// representation, base type, character code and options, and every trigger
// with its subject mode, parameter and return types and pointers; the last
// column of each line is the object's toString(). The
// generator's tables (jar/types.txt, jar/triggers.txt) are this program's
// output.
//
//	javac -cp <jar> -d <classes> DumpCompiler.java
//	java -cp <jar>:<classes> DumpCompiler <jar> <engine>/data/symbols > out.txt
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

public final class DumpCompiler {
    /** Calls a getter; a getter that throws (a meta type has no character code) gives null. */
    static Object get(Object o, String getter) throws Exception {
        Method m = o.getClass().getMethod(getter);
        m.setAccessible(true);
        try {
            return m.invoke(o);
        } catch (java.lang.reflect.InvocationTargetException e) {
            return null;
        }
    }

    static Object field(Object o, String name) throws Exception {
        Field f = o.getClass().getDeclaredField(name);
        f.setAccessible(true);
        return f.get(o);
    }

    static String options(Object type) throws Exception {
        Object opt = get(type, "getOptions");
        StringBuilder sb = new StringBuilder();
        for (Method m : new TreeMap<String, Method>() {{
            for (Method x : opt.getClass().getMethods()) {
                if (x.getName().startsWith("getAllow") && x.getParameterCount() == 0) put(x.getName(), x);
            }
        }}.values()) {
            if (sb.length() > 0) sb.append(',');
            sb.append(Character.toLowerCase(m.getName().charAt(8))).append(m.getName().substring(9)).append('=').append(m.invoke(opt));
        }
        return sb.toString();
    }

    static String typeName(Object type) throws Exception {
        return type == null ? "-" : String.valueOf(get(type, "getRepresentation"));
    }

    public static void main(String[] a) throws Exception {
        String pkg = "me.filby.neptune.";
        Class<?> writerIface = Class.forName(pkg + "runescript.compiler.writer.ScriptWriter");
        Object writer = Proxy.newProxyInstance(writerIface.getClassLoader(), new Class<?>[] {writerIface}, (InvocationHandler) (p, m, args) -> null);
        Class<?> mapperClass = Class.forName(pkg + "serverscript.compiler.SymbolMapper");
        Object mapper = mapperClass.getConstructor().newInstance();
        Class<?> compilerClass = Class.forName(pkg + "serverscript.compiler.ServerScriptCompiler");
        Constructor<?> ctor = compilerClass.getConstructors()[0];
        List<Path> none = new ArrayList<>();
        List<Path> symbols = new ArrayList<>();
        symbols.add(Paths.get(a[1]));
        Object compiler = ctor.newInstance(none, none, writer, new HashMap<String, Object>(), symbols, mapper);
        compilerClass.getMethod("setup").invoke(compiler);

        Object types = get(compiler, "getTypes");
        Map<?, ?> nameToType = (Map<?, ?>) field(types, "nameToType");
        for (Map.Entry<?, ?> e : new TreeMap<Object, Object>(nameToType).entrySet()) {
            Object t = e.getValue();
            Object code = get(t, "getCode");
            System.out.println("type\t" + e.getKey() + "\t" + typeName(t) + "\t" + t.getClass().getSimpleName() + "\t" + get(t, "getBaseType")
                + "\t" + (code == null ? "-" : Integer.toString((Character) code)) + "\t" + options(t) + "\t" + t);
        }
        Object triggers = get(compiler, "getTriggers");
        Map<?, ?> nameToTrigger = (Map<?, ?>) field(triggers, "nameToTrigger");
        for (Map.Entry<?, ?> e : new TreeMap<Object, Object>(nameToTrigger).entrySet()) {
            Object t = e.getValue();
            Object mode = get(t, "getSubjectMode");
            String subject = mode.getClass().getSimpleName();
            if (subject.equals("Type")) {
                subject = "Type:" + typeName(get(mode, "getType")) + ":category=" + get(mode, "getCategory") + ":global=" + get(mode, "getGlobal");
            }
            System.out.println("trigger\t" + e.getKey() + "\t" + get(t, "getId") + "\t" + subject
                + "\t" + get(t, "getAllowParameters") + "\t" + typeName(get(t, "getParameters"))
                + "\t" + get(t, "getAllowReturns") + "\t" + typeName(get(t, "getReturns")) + "\t" + get(t, "getPointers") + "\t" + t);
        }
    }
}
