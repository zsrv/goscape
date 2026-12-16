// ScriptRunner.execute's own errors, and what its catch makes of any error:
// the opcode name in front of the message, the file line, the backtrace.
//
// Each case is a handful of hand-built scripts run through the real
// ScriptRunner.execute with a player as `state.self`. Recorded: what the
// catch printed with console.error (the "script error: ..." line, the file,
// the backtrace) and the lines it sent the player through wrappedMessageGame,
// after the font split. One JSON object per line.
import fs from 'fs';

import { SITES, siteOf, mkPlayer, ScriptFile, ScriptProvider, ScriptOpcode } from './harness.mts';
import ScriptRunner from '#/engine/script/ScriptRunner.js';
import { ScriptOpcodeNameMap } from '#/engine/script/ScriptOpcode.js';

type Ins = [string | number, number?, string?]; // opcode name (or a bare number), int operand, string operand
interface Script {
    id: number;
    name: string;
    file: string; // source path: the report prints its base name
    pcs?: number[];
    lines?: number[];
    ops: Ins[];
}
interface Case {
    name: string;
    scripts: Script[]; // the first is the one that is run
    pc?: number; // state.pc before the run (default -1)
    opcount?: number;
    self?: boolean; // false: no player as state.self
}

const LOOP = { pc: 'ScriptRunner.ts:139', limit: 'ScriptRunner.ts:143', opcode: 'ScriptRunner.ts:151' }; // REVISION-SPECIFIC
export function runnerOps(dir: string) {
    const A = 910000;
    const B = 910001;
    const C = 910002;
    const D = 910003;
    const NONE = 910099;
    const src = (n: string) => `/src/scripts/_test/${n}.rs2`;
    const table = (n: number) => ({ pcs: Array.from({ length: n }, (_, i) => i), lines: Array.from({ length: n }, (_, i) => 10 + i * 2) });

    const cases: Case[] = [];
    const one = (name: string, ops: Ins[], extra: Partial<Case> = {}, t = true) => cases.push({ name, scripts: [{ id: A, name: '[proc,a]', file: src('a'), ...(t ? table(ops.length) : {}), ops }], ...extra });

    // --- an opcode with a name and no handler, plain and with a non-zero operand
    const HANDLERS: any = (ScriptRunner as any).HANDLERS;
    for (const [op, name] of [...ScriptOpcodeNameMap.entries()].sort((a, b) => a[0] - b[0])) {
        if (HANDLERS[op]) continue;
        one(`nohandler ${name}`, [['PUSH_CONSTANT_INT', 1], [name]]);
        one(`nohandler ${name} operand 1`, [['PUSH_CONSTANT_INT', 1], [name, 1]]);
    }
    // --- an opcode with neither
    one('unknown 9999', [[9999]]);
    one('unknown 9999 operand 1', [[9999, 1]]);
    one('unknown 45 (below POP_ARRAY_INT) operand 1', [[45, 1]]);
    // --- running off the end
    one('off the end', [['PUSH_CONSTANT_INT', 5]]);
    one('off the end, no line table', [['PUSH_CONSTANT_INT', 5]], {}, false);
    one('empty script', []);
    // --- the program counter
    one('pc at length', [['PUSH_CONSTANT_INT', 5], ['RETURN']], { pc: 2 });
    one('pc past length', [['PUSH_CONSTANT_INT', 5], ['RETURN']], { pc: 7 });
    one('pc -2', [['PUSH_CONSTANT_INT', 5], ['RETURN']], { pc: -2 });
    one('pc -9', [['PUSH_CONSTANT_INT', 5], ['RETURN']], { pc: -9 });
    one('pc past length and over the limit', [['RETURN']], { pc: 3, opcount: 600000 });
    // --- the instruction limit
    one('limit: loop ends on pop_int_discard', [['POP_INT_DISCARD'], ['BRANCH', -2]]);
    one('limit: loop ends on branch', [['POP_INT_DISCARD'], ['POP_INT_DISCARD'], ['BRANCH', -3]]);
    one('limit: loop of an op with a non-zero operand', [['PUSH_CONSTANT_INT', 3], ['MAP_CLOCK', 1], ['POP_INT_DISCARD'], ['POP_INT_DISCARD'], ['BRANCH', -5]]);
    one('limit: already over at the start', [['RETURN']], { opcount: 500001 });
    one('limit: exactly 500000 done at the start', [['RETURN']], { opcount: 500000 });
    one('limit: over on resume after an instruction', [['PUSH_CONSTANT_INT', 1], ['RETURN']], { pc: 0, opcount: 500001 });
    // --- a handler's throw, and the dot
    one('error', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']]);
    one('error operand 1', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 1]]);
    one('error operand 7', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 7]]);
    one('error operand -1', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', -1]]);
    one('error with an empty message', [['PUSH_CONSTANT_STRING', 0, ''], ['ERROR']]);
    one('error with a long message', [['PUSH_CONSTANT_STRING', 0, 'the quick brown fox jumps over the lazy dog and keeps on running until the chat box has no more room for it on one line'], ['ERROR']]);
    one('error with a word longer than a line', [['PUSH_CONSTANT_STRING', 0, 'W'.repeat(80)], ['ERROR']]);
    one('error with a word longer than a packet', [['PUSH_CONSTANT_STRING', 0, 'W'.repeat(261)], ['ERROR']]);
    one('push_varp no player', [['PUSH_VARP', 3]], { self: false });
    one('push_varp secondary', [['PUSH_VARP', 3 | (1 << 16)]]);
    one('pop_varn secondary', [['PUSH_CONSTANT_INT', 1], ['POP_VARN', 2 | (1 << 16)]]);
    one('pop_varn primary', [['PUSH_CONSTANT_INT', 1], ['POP_VARN', 2]]);
    one('gosub_with_params to nothing', [['GOSUB_WITH_PARAMS', NONE]]);
    one('jump_with_params to nothing', [['JUMP_WITH_PARAMS', NONE]]);
    one('gosub to nothing', [['PUSH_CONSTANT_INT', NONE], ['GOSUB']]);
    one('define_array', [['DEFINE_ARRAY', 1]]);
    one('validator', [['PUSH_CONSTANT_INT', -1], ['NC_NAME']]);
    one('validator secondary', [['PUSH_CONSTANT_INT', -1], ['NC_NAME', 1]]);
    one('pointer', [['NPC_COORD']]);
    one('pointer secondary', [['NPC_COORD', 1]]);
    one('protected pointer', [['PUSH_CONSTANT_INT', 1], ['P_DELAY']], { self: false });
    // --- the backtrace
    const err: Ins[] = [['PUSH_CONSTANT_STRING', 0, 'deep'], ['ERROR']];
    const script = (id: number, n: string, ops: Ins[], t = true): Script => ({ id, name: `[proc,${n}]`, file: src(n), ...(t ? table(ops.length) : {}), ops });
    cases.push({ name: 'gosub a>b', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', err)] });
    cases.push({ name: 'gosub a>b>c', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', [['PUSH_CONSTANT_INT', 0], ['POP_INT_DISCARD'], ['GOSUB_WITH_PARAMS', C], ['RETURN']]), script(C, 'c', err)] });
    cases.push({ name: 'gosub a>b>c>d', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ['RETURN']]), script(C, 'c', [['PUSH_CONSTANT_INT', 0], ['POP_INT_DISCARD'], ['GOSUB_WITH_PARAMS', D], ['RETURN']]), script(D, 'd', err)] });
    cases.push({ name: 'gosub a>b, return, error in a', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ...err]), script(B, 'b', [['RETURN']])] });
    cases.push({ name: 'gosub a>b>c, both return, gosub a>d', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['GOSUB_WITH_PARAMS', D], ['RETURN']]), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ['RETURN']]), script(C, 'c', [['RETURN']]), script(D, 'd', err)] });
    cases.push({ name: 'jump a>b', scripts: [script(A, 'a', [['JUMP_WITH_PARAMS', B]]), script(B, 'b', err)] });
    cases.push({ name: 'jump a>b>c', scripts: [script(A, 'a', [['JUMP_WITH_PARAMS', B]]), script(B, 'b', [['JUMP_WITH_PARAMS', C]]), script(C, 'c', err)] });
    cases.push({ name: 'gosub a>b, jump b>c', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', [['JUMP_WITH_PARAMS', C]]), script(C, 'c', err)] });
    cases.push({ name: 'gosub a>b, jump b>c, gosub c>d', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', [['JUMP_WITH_PARAMS', C]]), script(C, 'c', [['GOSUB_WITH_PARAMS', D], ['RETURN']]), script(D, 'd', err)] });
    cases.push({ name: 'jump a>b, gosub b>c, return, error in b', scripts: [script(A, 'a', [['JUMP_WITH_PARAMS', B]]), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ...err]), script(C, 'c', [['RETURN']])] });
    cases.push({ name: 'jump a>b, gosub b>c, c returns, b returns into nothing', scripts: [script(A, 'a', [['JUMP_WITH_PARAMS', B]]), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ['RETURN']]), script(C, 'c', [['RETURN']])] });
    cases.push({ name: 'gosub a>b>c, jump c>d, gosub d>a2', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']]), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ['RETURN']]), script(C, 'c', [['JUMP_WITH_PARAMS', D]]), script(D, 'd', [['GOSUB_WITH_PARAMS', NONE - 1], ['RETURN']]), script(NONE - 1, 'e', err)] });
    cases.push({ name: 'gosub by id on the stack a>b', scripts: [script(A, 'a', [['PUSH_CONSTANT_INT', B], ['GOSUB'], ['RETURN']]), script(B, 'b', err)] });
    cases.push({ name: 'gosub a>b, no line tables', scripts: [script(A, 'a', [['GOSUB_WITH_PARAMS', B], ['RETURN']], false), script(B, 'b', [['GOSUB_WITH_PARAMS', C], ['RETURN']], false), script(C, 'c', err, false)] });
    {
        // a line table that starts after pc 0 and has gaps
        const b = script(B, 'b', [['PUSH_CONSTANT_INT', 0], ['POP_INT_DISCARD'], ['GOSUB_WITH_PARAMS', C], ['RETURN']]);
        b.pcs = [2, 3];
        b.lines = [40, 41];
        const c = script(C, 'c', [['PUSH_CONSTANT_INT', 0], ['POP_INT_DISCARD'], ...err]);
        c.pcs = [0, 3];
        c.lines = [7, 9];
        const a = script(A, 'a', [['PUSH_CONSTANT_INT', 0], ['POP_INT_DISCARD'], ['GOSUB_WITH_PARAMS', B], ['RETURN']]);
        a.pcs = [1, 3];
        a.lines = [5, 6];
        cases.push({ name: 'sparse line tables', scripts: [a, b, c] });
    }
    {
        // 50 nested gosubs, then the 51st: stack overflow, and a 50-frame backtrace
        const a = script(A, 'a', [['GOSUB_WITH_PARAMS', A], ['RETURN']]);
        cases.push({ name: 'recursion to the frame limit', scripts: [a] });
    }

    const out: string[] = [
        '# ScriptRunner.execute of Engine-TS 3c16994c (the rev-245.2 pin), RUN under bun: one JSON',
        '# object per line. "scripts" are built by hand (ops: [opcode name or number, int operand,',
        '# string operand]); the first is run with state.pc = "pc" (default -1) and state.opcount =',
        '# "opcount", with a player as state.self unless "self" is false. "exec" is the execution',
        '# state it ended in; "console" is what the catch printed with console.error — the "script',
        '# error: ..." line, the file, an empty line, the backtrace — and "mes" what it sent the',
        '# player with wrappedMessageGame, one entry per MESSAGE_GAME after the font split.',
        '# Generated by ts245gen/runner.mts.'
    ];
    const opnum = (o: string | number) => {
        if (typeof o === 'number') return o;
        const v = (ScriptOpcode as any)[o] ?? [...ScriptOpcodeNameMap.entries()].find(([, n]) => n === o)?.[0];
        if (v === undefined) throw new Error('no opcode ' + o);
        return v;
    };
    for (const c of cases) {
        const files: any[] = [];
        for (const d of c.scripts) {
            const f: any = new ScriptFile(d.id);
            f.opcodes = d.ops.map(o => opnum(o[0]));
            f.intOperands = d.ops.map(o => o[1] ?? 0);
            f.stringOperands = d.ops.map(o => o[2] ?? '');
            f.info.scriptName = d.name;
            f.info.sourceFilePath = d.file;
            f.info.pcs = d.pcs ?? [];
            f.info.lines = d.lines ?? [];
            (ScriptProvider as any).scripts[d.id] = f;
            files.push(f);
        }
        const mes: string[] = [];
        let player: any = null;
        if (c.self !== false) {
            player = mkPlayer(1);
            player.messageGame = (m: string) => mes.push(m);
        }
        const state: any = ScriptRunner.init(files[0], player);
        if (c.pc !== undefined) state.pc = c.pc;
        if (c.opcount !== undefined) state.opcount = c.opcount;
        const lines: string[] = [];
        const realError = console.error;
        const realLog = console.log;
        console.error = (...a: any[]) => lines.push(a.map(x => String(x)).join(' '));
        console.log = () => {};
        // where the error was thrown, for the coverage of the throw sites: the
        // runner calls the handlers through its table, so a throw is seen there
        let at = '';
        const wrapped = new Map<number, any>();
        for (const f of files) {
            for (const op of f.opcodes) {
                const h = HANDLERS[op];
                if (!h || wrapped.has(op)) continue;
                wrapped.set(op, h);
                HANDLERS[op] = (st: any) => {
                    try {
                        h(st);
                    } catch (e) {
                        at = siteOf(e);
                        throw e;
                    }
                };
            }
        }
        let exec: number;
        try {
            exec = ScriptRunner.execute(state);
        } finally {
            for (const [op, h] of wrapped) HANDLERS[op] = h;
            console.error = realError;
            console.log = realLog;
        }
        if (exec === -1) {
            // thrown by the loop itself: its message tells which of its throws it is
            const first = lines.find(l => l.startsWith('script error: ')) ?? '';
            at ||= /Invalid program counter/.test(first) ? LOOP.pc : /Too many instructions/.test(first) ? LOOP.limit : LOOP.opcode;
            SITES.set(at, (SITES.get(at) ?? 0) + 1);
        }
        for (const d of c.scripts) delete (ScriptProvider as any).scripts[d.id];
        // the first console line of a player's error is printError's, with the clock in it
        const console_ = lines.filter(l => !/\tERROR\t|ERROR.*script error - /.test(l));
        const names: Record<number, string> = { [-1]: 'ABORTED', 0: 'RUNNING', 1: 'FINISHED' };
        out.push(JSON.stringify({ name: c.name, scripts: c.scripts.map(s => ({ ...s, ops: s.ops.map(o => [opnum(o[0]), o[1] ?? 0, o[2] ?? '']) })), pc: c.pc ?? -1, opcount: c.opcount ?? 0, self: c.self !== false, exec: names[exec] ?? String(exec), pcAfter: state.pc, console: console_, mes }));
    }
    fs.writeFileSync(`${dir}/ts245_runner_vectors.txt`, out.join('\n') + '\n');
    console.log(`ts245_runner_vectors.txt: ${cases.length} cases`);
}
