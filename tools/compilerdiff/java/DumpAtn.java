// DumpAtn <parser|lexer> [rule...] — print the ATN of the jar's generated RuneScriptParser / RuneScriptLexer, rule by rule
import org.antlr.v4.runtime.*;
import org.antlr.v4.runtime.atn.*;
import org.antlr.v4.runtime.misc.*;
import java.util.*;

public class DumpAtn {
    public static void main(String[] a) throws Exception {
        boolean lexer = a[0].equals("lexer");
        Class<?> c = Class.forName("me.filby.neptune.runescript.antlr." + (lexer ? "RuneScriptLexer" : "RuneScriptParser"));
        ATN atn = (ATN) c.getField("_ATN").get(null);
        String[] rules = (String[]) c.getField("ruleNames").get(null);
        Vocabulary v = (Vocabulary) c.getField("VOCABULARY").get(null);
        if (lexer) {
            String[] modes = (String[]) c.getField("modeNames").get(null);
            System.out.println("modes: " + Arrays.toString(modes));
            for (int m = 0; m < atn.modeToStartState.size(); m++) {
                StringBuilder sb = new StringBuilder("mode " + modes[m] + ":");
                for (Transition t : atn.modeToStartState.get(m).getTransitions()) sb.append(' ').append(rules[t.target.ruleIndex]);
                System.out.println(sb);
            }
            System.out.println("actions: " + Arrays.toString(atn.lexerActions));
        }
        Set<String> want = new HashSet<>(Arrays.asList(a).subList(1, a.length));
        for (int r = 0; r < rules.length; r++) {
            if (!want.isEmpty() && !want.contains(rules[r])) continue;
            System.out.println("rule " + rules[r] + (lexer ? " -> token " + v.getSymbolicName(atn.ruleToTokenType[r]) : ""));
            Deque<ATNState> q = new ArrayDeque<>(); Set<Integer> seen = new TreeSet<>();
            q.add(atn.ruleToStartState[r]);
            List<ATNState> order = new ArrayList<>();
            while (!q.isEmpty()) {
                ATNState s = q.poll();
                if (!seen.add(s.stateNumber)) continue;
                order.add(s); if (s instanceof RuleStopState) continue;
                for (Transition t : s.getTransitions()) {
                    if (t instanceof RuleTransition) q.add(((RuleTransition) t).followState); else q.add(t.target);
                }
            }
            order.sort(Comparator.comparingInt(s -> s.stateNumber));
            for (ATNState s : order) {
                StringBuilder sb = new StringBuilder("  " + s.stateNumber + " " + ATNState.serializationNames.get(s.getStateType()) + (s instanceof DecisionState ? " d" + ((DecisionState) s).decision : "") + ":");
                for (Transition t : s.getTransitions()) {
                    String l;
                    if (t instanceof RuleTransition) l = "<" + rules[((RuleTransition) t).ruleIndex] + (lexer ? "" : "[" + ((RuleTransition) t).precedence + "]") + ">->" + ((RuleTransition) t).followState.stateNumber;
                    else if (t instanceof PredicateTransition) l = "{pred " + ((PredicateTransition) t).ruleIndex + ":" + ((PredicateTransition) t).predIndex + "}?->" + t.target.stateNumber;
                    else if (t instanceof PrecedencePredicateTransition) l = "{prec>=" + ((PrecedencePredicateTransition) t).precedence + "}?->" + t.target.stateNumber;
                    else if (t instanceof ActionTransition) l = "{act " + ((ActionTransition) t).actionIndex + "}->" + t.target.stateNumber;
                    else if (t.isEpsilon()) l = "e->" + t.target.stateNumber;
                    else if (t instanceof NotSetTransition) l = "~" + lab(t.label(), v, lexer) + "->" + t.target.stateNumber;
                    else if (t instanceof WildcardTransition) l = ".->" + t.target.stateNumber;
                    else l = lab(t.label(), v, lexer) + "->" + t.target.stateNumber;
                    sb.append(' ').append(l);
                }
                System.out.println(sb);
            }
        }
    }
    static String lab(IntervalSet s, Vocabulary v, boolean lexer) {
        if (!lexer) return s.toString(v);
        StringBuilder sb = new StringBuilder("[");
        for (Interval i : s.getIntervals()) { sb.append(ch(i.a)); if (i.b != i.a) sb.append('-').append(ch(i.b)); sb.append(' '); }
        return sb.toString().trim() + "]";
    }
    static String ch(int c) { return c >= 33 && c < 127 ? "'" + (char) c + "'" : "U+" + Integer.toHexString(c); }
}
