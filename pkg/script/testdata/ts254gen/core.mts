// CoreOps: the language opcodes — constants, locals, branches, calls, the
// var commands.
import CoreOps from '#/engine/script/handlers/CoreOps.js';
import { Suite, DOC, PREPS, resetHeader, tok, TOK, ScriptFile, ScriptProvider, World, onWorldReset } from './harness.mts';
import * as C from './cfgs.mts';

const SEC = 0x10000;

/** the scripts the call opcodes can name; the Go test registers the same */
export const SCRIPTS: Record<string, { id: number; ints: number; strs: number; il: number; sl: number }> = {
    PROC: { id: 900001, ints: 2, strs: 1, il: 3, sl: 2 },
    CALLER: { id: 900002, ints: 0, strs: 0, il: 2, sl: 1 },
    PROC0: { id: 900003, ints: 0, strs: 0, il: 0, sl: 0 }
};

export function registerScripts() {
    for (const [name, d] of Object.entries(SCRIPTS)) {
        const f = new ScriptFile(d.id);
        f.intArgCount = d.ints;
        f.stringArgCount = d.strs;
        f.intLocalCount = d.il;
        f.stringLocalCount = d.sl;
        f.opcodes = [0, 0, 0, 0, 0, 0, 0, 0, 0, 0];
        f.intOperands = f.opcodes.map(() => 0);
        f.stringOperands = f.opcodes.map(() => '');
        f.info.scriptName = `[proc,${name.toLowerCase()}]`;
        (ScriptProvider as any).scripts[d.id] = f;
        tok(name, d.id);
    }
    tok('NOSCRIPT', 900099);
}

export function coreOps(dir: string) {
    resetHeader();
    registerScripts();
    onWorldReset(() => {
        (World.vars as Int32Array).fill(0);
        (World as any).varsString = new Array(World.varsString.length);
    });
    const s = new Suite(CoreOps, 'CoreOps');
    const varps = C.all<any>(C.VarPlayerType);
    const run = C.VarPlayerType.RUN;
    const vOpen = C.varp('VARP', varps.find(v => !v.protect && !v.transmit && v.id !== run));
    const vProt = C.varp('VARPPROT', varps.find(v => v.protect && !v.transmit));
    const vTx = C.varp('VARPTX', varps.find(v => v.transmit && !v.protect && v.id !== run) ?? varps.find(v => v.transmit && v.id !== run));
    tok('VARPCOUNT', C.VarPlayerType.count);
    const varpOps: string[] = [];
    for (const [name, v] of [['VARP', vOpen], ['VARPPROT', vProt], ['VARPTX', vTx]] as [string, any][]) {
        tok(name + '2', v.id | SEC);
        varpOps.push(name, name + '2');
    }
    tok('VARPX', 0xfffe);
    tok('VARPX2', 0xfffe | SEC);
    varpOps.push('VARPCOUNT', 'VARPX', 'VARPX2');
    PREPS.varp = (fx, arg) => {
        // every bound player holds 77 in the three varps
        for (const p of [fx.P1, fx.P2]) if (p) for (const v of [vOpen, vProt, vTx]) p.vars[v.id] = Number(arg);
    };
    const PL = ['-', 'p', 'pP', 'q', 'qQ', 'pq', 'pPq', 'pqQ', 'pPqQ'];
    s.add('PUSH_VARP', '', { operands: varpOps, setups: PL, prep: [[], ['varp=77']] });
    s.add('POP_VARP', '7', { operands: varpOps, setups: PL, noalts: true, extra: ['0', 'N', '127', '128', '-128', '-129', '2147483647'] });

    // REVISION-SPECIFIC (2e3bcf43): the 254 content has six varbits, all one bit
    // wide and all on one protected varp. The cases below also need a varbit
    // several bits wide on an unprotected varp and one on a protected varp, so
    // two are appended to the table (they are dumped as "#cfg varbit" lines like
    // the real ones, and the Go test builds them from those).
    {
        const VB: any = C.VarBitType;
        const synth = (name: string, basevar: number, startbit: number, endbit: number) => {
            const v = new VB(VB.configs.length);
            v.debugname = name;
            v.basevar = basevar;
            v.startbit = startbit;
            v.endbit = endbit;
            VB.configs.push(v);
            VB.configNames.set(name, v.id);
        };
        const have = C.all<any>(C.VarBitType);
        const isWide = (b: any) => b.endbit - b.startbit >= 2 && b.endbit - b.startbit < 30;
        if (!have.some(b => !varps[b.basevar].protect && isWide(b))) synth('gen_varbit_open', vOpen.id, 3, 9);
        if (!have.some(b => varps[b.basevar].protect && isWide(b))) synth('gen_varbit_prot', vProt.id, 4, 10);
    }
    const bits = C.all<any>(C.VarBitType);
    const wide = (b: any) => b.endbit - b.startbit >= 2 && b.endbit - b.startbit < 30;
    const bOpen = C.varbit('VARBIT', bits.find(b => !varps[b.basevar].protect && wide(b)) ?? bits.find(b => !varps[b.basevar].protect));
    const bProt = C.varbit('VARBITPROT', bits.find(b => varps[b.basevar].protect && wide(b)));
    const bOne = C.varbit('VARBIT1', bits.find(b => b.endbit === b.startbit && b.startbit > 0) ?? bits.find(b => b.endbit === b.startbit));
    tok('VARBITCOUNT', C.VarBitType.count);
    const bitOps: string[] = [];
    for (const [name, b] of [['VARBIT', bOpen], ['VARBITPROT', bProt], ['VARBIT1', bOne]] as [string, any][]) {
        C.varp(name + '_BASE', varps[b.basevar]);
        tok(name + '2', b.id | SEC);
        bitOps.push(name, name + '2');
    }
    bitOps.push('VARBITCOUNT', 'VARPX', 'VARPX2');
    PREPS.varbase = (fx, arg) => {
        for (const p of [fx.P1, fx.P2]) if (p) for (const b of [bOpen, bProt, bOne]) p.vars[b.basevar] = Number(arg);
    };
    const maxOpen = (1 << (bOpen.endbit - bOpen.startbit + 1)) - 1;
    s.add('PUSH_VARBIT', '', { operands: bitOps, setups: PL, prep: [[], ['varbase=-1'], ['varbase=1431655765']] });
    s.add('POP_VARBIT', '1', { operands: bitOps, setups: PL, noalts: true, extra: ['0', 'N', String(maxOpen), String(maxOpen + 1), '2', '2147483647'], prep: [[], ['varbase=-1']] });

    const varns = C.all<any>(C.VarNpcType);
    C.varn('VARN', varns[0]);
    tok('VARN2', varns[0].id | SEC);
    tok('VARNCOUNT', C.VarNpcType.count);
    PREPS.varn = (fx, arg) => {
        for (const n of [fx.N1, fx.N2]) if (n) n.vars[varns[0].id] = Number(arg) + (n === fx.N2 ? 1 : 0);
    };
    const NP = ['-', 'n', 'm', 'nm'];
    s.add('PUSH_VARN', '', { operands: ['VARN', 'VARN2', 'VARNCOUNT', 'VARPX', 'VARPX2'], setups: NP, prep: [[], ['varn=55']] });
    s.add('POP_VARN', '7', { operands: ['VARN', 'VARN2', 'VARNCOUNT', 'VARPX', 'VARPX2'], setups: NP, noalts: true, extra: ['0', 'N', '2147483647'] });

    const varss = C.all<any>(C.VarSharedType);
    const si = C.vars('VARS', varss.find(v => v.type !== 115));
    const ss = C.vars('VARSSTR', varss.find(v => v.type === 115));
    tok('VARSCOUNT', C.VarSharedType.count);
    PREPS.vars = () => {
        World.vars[si.id] = 4242;
        World.varsString[ss.id] = 'shared';
    };
    s.add('PUSH_VARS', '', { operands: ['VARS', 'VARSSTR', 'VARSCOUNT', 'VARPX'], setups: ['-'], prep: [[], ['vars']] });
    s.add('POP_VARS', '7', { operands: ['VARS', 'VARSCOUNT', 'VARPX'], setups: ['-'], noalts: true, extra: ['0', 'N', '-2147483648'] });
    s.add('POP_VARS', '', { operands: ['VARSSTR'], setups: ['-'], strs: ['text'], strAlts: [['']] });

    s.add('PUSH_CONSTANT_INT', '', { operands: [0, 5, -1, 2147483647, -2147483648], setups: ['-'] });
    for (const sop of ['hello', '', 'a|b']) s.add('PUSH_CONSTANT_STRING', '', { setups: ['-'], sop });

    PREPS.locals = fx => {
        fx.state.intLocals = [10, 20, 30];
        fx.state.stringLocals = ['a', 'b'];
    };
    const L = [[], ['locals']];
    s.add('PUSH_INT_LOCAL', '', { operands: [0, 1, 2], setups: ['-'], prep: [['locals']] });
    s.add('POP_INT_LOCAL', '7', { operands: [0, 1, 2], setups: ['-'], noalts: true, extra: ['0', 'N'], prep: [['locals']] });
    s.add('PUSH_STRING_LOCAL', '', { operands: [0, 1], setups: ['-'], prep: [['locals']] });
    s.add('POP_STRING_LOCAL', '', { operands: [0, 1], setups: ['-'], strs: ['x'], strAlts: [['']], prep: [['locals']] });
    void L;

    const CMP = ['1,2', '2,1', '2,2', 'N,N', 'N,0', '0,N', '-2147483648,2147483647', '2147483647,-2147483648', '0,0'];
    s.add('BRANCH', '', { operands: [5, -3, 0, 1000], setups: ['-'] });
    for (const op of ['BRANCH_NOT', 'BRANCH_EQUALS', 'BRANCH_LESS_THAN', 'BRANCH_GREATER_THAN', 'BRANCH_LESS_THAN_OR_EQUALS', 'BRANCH_GREATER_THAN_OR_EQUALS']) {
        s.add(op, '1,2', { operands: [5, -3], setups: ['-'], noalts: true, extra: CMP });
    }
    s.add('POP_INT_DISCARD', '5', { setups: ['-'], noalts: true, extra: ['5,6'] });
    s.add('POP_STRING_DISCARD', '', { setups: ['-'], strs: ['x'], strAlts: [['x', 'y']] });

    PREPS.frames = (fx, arg) => {
        const st = fx.state;
        const caller = ScriptProvider.get(SCRIPTS.CALLER.id)!;
        for (let i = 0; i < Number(arg); i++) {
            st.frames[st.fp++] = { script: caller, pc: 7, intLocals: [1, 2], stringLocals: ['z'] };
            st.debugFrames[st.debugFp++] = { script: caller, pc: 7 };
        }
    };
    s.add('RETURN', '', { setups: ['-'], prep: [[], ['frames=1'], ['frames=2'], ['locals', 'frames=1']] });
    s.add('JOIN_STRING', '', { operands: [2, 3, 0, 1], setups: ['-'], strs: ['a', 'b', 'c'] });
    s.add('JOIN_STRING', '', { operands: [2], setups: ['-'], strs: ['', ''], strAlts: [['x', '']] });

    const F = [[], ['locals'], ['frames=1'], ['frames=49'], ['frames=50']];
    s.add('GOSUB', '11,22,PROC', { setups: ['-'], noalts: true, extra: ['11,22,NOSCRIPT', '11,22,N', '11,22,PROC0', '11,22,CALLER'], strs: ['s', 't'], prep: F });
    s.add('JUMP', '11,22,PROC', { setups: ['-'], noalts: true, extra: ['11,22,NOSCRIPT', '11,22,N', '11,22,PROC0'], strs: ['s', 't'], prep: F });
    s.add('GOSUB_WITH_PARAMS', '11,22', { operands: ['PROC', 'NOSCRIPT', 'PROC0', 'N'], setups: ['-'], noalts: true, strs: ['s', 't'], prep: F });
    s.add('JUMP_WITH_PARAMS', '11,22', { operands: ['PROC', 'NOSCRIPT', 'PROC0', 'N'], setups: ['-'], noalts: true, strs: ['s', 't'], prep: F });

    for (const op of ['DEFINE_ARRAY', 'PUSH_ARRAY_INT', 'POP_ARRAY_INT']) s.add(op, '3,4', { operands: [0, 1], setups: ['-'], noalts: true });

    PREPS.switch = fx => {
        fx.state.script.switchTables = [{ 5: 10, 7: -2, 0: 3, 9: 0, [-1]: 4 }];
    };
    s.add('SWITCH', '5', { operands: [0, 1], setups: ['-'], noalts: true, extra: ['6', '7', '0', '9', 'N', '2147483647'], prep: [['switch'], []] });

    s.write(dir, 'ts254_coreops_vectors.txt', [
        ...DOC,
        '',
        'CoreOps.ts. The var opcodes carry the var id in the low 16 bits of the',
        'operand and "secondary" in bit 16 (tokens ending in 2). prep varp=N /',
        'varbase=N / varn=N seed the vars the tokens name on every bound entity',
        '(the second npc gets N+1); vars seeds the two shared vars with 4242 and',
        '"shared"; locals gives the state int locals [10,20,30] and string locals',
        '["a","b"]; frames=N pushes N call frames of script CALLER at pc 7 with',
        'locals [1,2] / ["z"]; switch gives the script the switch table',
        '{5: 10, 7: -2, 0: 3, 9: 0, -1: 4}. PROC takes two ints and a string and',
        'has 3 int / 2 string locals; PROC0 and CALLER take nothing.'
    ]);
}
