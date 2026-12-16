// ScriptRunner.execute: the errors of the interpreter loop itself, and what
// its catch makes of any error — the message with the opcode in front, what
// the player is sent, what goes to the console.
//
// Each case is a handful of small scripts given instruction by instruction;
// the first is started on a player, an npc or nothing and run with the real
// ScriptRunner.execute. Recorded: how the state ends up, every string handed
// to Player.wrappedMessageGame (what the report says), every string that
// reaches Player.messageGame (the same after the split at the chat box's
// width — one MESSAGE_GAME each), and every console.error line.
import fs from 'fs';

import ScriptRunner from '#/engine/script/ScriptRunner.js';
import { ScriptOpcodeNameMap } from '#/engine/script/ScriptOpcode.js';
import VarPlayerType from '#/cache/config/VarPlayerType.js';
import FontType from '#/cache/config/FontType.js';
import ScriptVarType from '#/cache/config/ScriptVarType.js';
import { ScriptOpcode, ScriptState, ScriptFile, ScriptPointer, ScriptProvider, Npc, EntityLifeCycle, Environment, mkPlayer, FIX, SITES, siteOf } from './harness.mts';

type Op = [string, number?, string?];
interface RScript {
    id: number;
    name: string;
    file: string;
    ops: Op[];
    /** the line table: pcs[i] is the first pc of lines[i] */
    pcs?: number[];
    lines?: number[];
    ints?: number; // int arguments it takes
    strs?: number;
    il?: number; // int locals
    sl?: number;
}
interface RCase {
    name: string;
    self: 'player' | 'npc' | 'none';
    /** pointers set and entities bound: p P q Q n (as in the handler vectors) */
    setup: string;
    scripts: RScript[];
    /** a varp the case refers to, for the Go side's configs */
    varp?: { id: number; name: string; protect: boolean };
}

const EXEC: Record<number, string> = { [-1]: 'ABORTED', 0: 'RUNNING', 1: 'FINISHED', 2: 'SUSPENDED', 3: 'PAUSEBUTTON', 4: 'COUNTDIALOG', 5: 'NPC_SUSPENDED', 6: 'WORLD_SUSPENDED' };

function build(d: RScript): ScriptFile {
    const f = new ScriptFile(d.id);
    f.info.scriptName = d.name;
    f.info.sourceFilePath = 'scripts/' + d.file;
    f.info.pcs = d.pcs ?? [];
    f.info.lines = d.lines ?? [];
    f.intArgCount = d.ints ?? 0;
    f.stringArgCount = d.strs ?? 0;
    f.intLocalCount = d.il ?? d.ints ?? 0;
    f.stringLocalCount = d.sl ?? d.strs ?? 0;
    d.ops.forEach(([name, operand, text], i) => {
        const opcode = name.startsWith('#') ? parseInt(name.substring(1)) : (ScriptOpcode as any)[name];
        if (opcode === undefined) throw new Error('no opcode ' + name);
        f.opcodes[i] = opcode;
        f.intOperands[i] = operand ?? 0;
        f.stringOperands[i] = text ?? '';
    });
    return f;
}

function run(c: RCase): string {
    const files = c.scripts.map(build);
    for (const f of files) (ScriptProvider as any).scripts[f.id] = f;
    const state: any = new ScriptState(files[0]);
    const wrapped: string[] = [];
    const sent: string[] = [];
    const s = c.setup;
    let player: any = null;
    if (s.includes('p')) {
        player = mkPlayer(1);
        state._activePlayer = player;
        state.pointerAdd(ScriptPointer.ActivePlayer);
    }
    if (s.includes('P')) state.pointerAdd(ScriptPointer.ProtectedActivePlayer);
    if (s.includes('q')) {
        state._activePlayer2 = mkPlayer(2);
        state.pointerAdd(ScriptPointer.ActivePlayer2);
    }
    if (s.includes('Q')) state.pointerAdd(ScriptPointer.ProtectedActivePlayer2);
    let npc: any = null;
    if (s.includes('n') || c.self === 'npc') {
        npc = new Npc(FIX.level, FIX.x + 1, FIX.z + 1, 1, 1, EntityLifeCycle.RESPAWN, 1, FIX.npcType, 0 as any, 0 as any);
        state._activeNpc = npc;
        state.pointerAdd(ScriptPointer.ActiveNpc);
    }
    if (c.self === 'player') {
        if (!player) throw new Error(c.name + ': self is a player, none bound');
        state.self = player;
        const real = player.wrappedMessageGame;
        player.wrappedMessageGame = function (mes: string) {
            wrapped.push(mes);
            real.call(player, mes);
        };
        player.messageGame = (mes: string) => sent.push(mes);
    } else if (c.self === 'npc') {
        state.self = npc;
    }
    const lines: string[] = [];
    const realError = console.error;
    // printError(message) prints (time, 'ERROR', message): the message is what is kept
    console.error = (...a: any[]) => lines.push(a.length === 3 ? 'printError ' + a[2] : a.join(' '));
    let at = '';
    const handlers: any = (ScriptRunner as any).HANDLERS;
    // where the error was thrown, for the coverage of throw sites: the handlers are
    // called through a table, so the throw is seen by wrapping the entries used
    const wrappedOps = new Map<number, any>();
    for (const f of files) {
        for (const op of f.opcodes) {
            if (handlers[op] && !wrappedOps.has(op)) {
                const h = handlers[op];
                wrappedOps.set(op, h);
                handlers[op] = (st: any) => {
                    try {
                        h(st);
                    } catch (e) {
                        at = siteOf(e);
                        throw e;
                    }
                };
            }
        }
    }
    let exec: number;
    try {
        exec = ScriptRunner.execute(state);
    } finally {
        console.error = realError;
        for (const [op, h] of wrappedOps) handlers[op] = h;
        for (const f of files) delete (ScriptProvider as any).scripts[f.id];
    }
    if (exec === ScriptState.ABORTED && at === '') {
        // thrown by the loop: which of its three throws is told by the message
        const first = lines.find(l => l.startsWith('script error: ')) ?? '';
        at = /Invalid program counter/.test(first) ? 'ScriptRunner.ts:141' : /Too many instructions/.test(first) ? 'ScriptRunner.ts:145' : /Unhandled command/.test(first) ? 'ScriptRunner.ts:153' : '?';
    }
    if (at !== '') SITES.set(at, (SITES.get(at) ?? 0) + 1);
    const result = { exec: EXEC[exec], script: state.script.id, pc: state.pc, opcount: state.opcount, wrapped, sent, console: lines, at };
    const out = [c.name, JSON.stringify(c), JSON.stringify(result)];
    for (const x of out) if (x.includes('\t') || x.includes('\n')) throw new Error('separator in field: ' + x);
    return out.join('\t');
}

export function runnerOps(dir: string) {
    (Environment as any).NODE_PRODUCTION = false;
    const A = 910001;
    const B = 910002;
    const C = 910003;
    const D = 910004;
    const one = (name: string, self: RCase['self'], setup: string, ops: Op[], extra: Partial<RScript> = {}): RCase => ({
        name,
        self,
        setup,
        scripts: [{ id: A, name: '[proc,a]', file: 'a.rs2', ops, pcs: [0, 2, 3], lines: [10, 11, 13], ...extra }]
    });
    const varp = VarPlayerType.configs.find((v: any) => v.protect && v.type !== ScriptVarType.STRING)!;
    const long = 'a script error whose text is far longer than one line of the chat box can hold, so that the report of it has to be broken at the width of the box into several game messages, each of them sent on its own';

    const cases: RCase[] = [
        // --- the loop's own throws (ScriptRunner.ts:140-154)
        one('branch past the end', 'player', 'pP', [['BRANCH', 100]]),
        one('branch before the start', 'player', 'pP', [['PUSH_CONSTANT_INT', 5], ['BRANCH', -10]]),
        one('branch to the last instruction and one more', 'player', 'pP', [['BRANCH', 1], ['RETURN'], ['RETURN']]),
        one('branch to exactly the length', 'player', 'pP', [['PUSH_CONSTANT_INT', 5], ['BRANCH', 1], ['RETURN']]),
        one('an endless loop', 'player', 'pP', [['BRANCH', -1]]),
        one('an endless loop that ends on a command with an operand', 'player', 'pP', [['MAP_CLOCK', 1], ['BRANCH', -2]]),
        one('an endless loop that ends on a command', 'player', 'pP', [['MAP_CLOCK'], ['BRANCH', -2]]),
        one('running off the end', 'player', 'pP', [['PUSH_CONSTANT_INT', 5]]),
        one('an empty script', 'player', 'pP', []),
        one('a command with a name and no handler', 'player', 'pP', [['PUSH_VARBIT', 3]]),
        one('a command with no name', 'player', 'pP', [['#9999']]),
        one('a command with no name and an operand', 'player', 'pP', [['#9999', 5]]),
        // --- a handler's throw, with the opcode in front
        one('error', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']]),
        one('error with an empty message', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, ''], ['ERROR']]),
        one('a long message', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, long], ['ERROR']]),
        one('a message with a word wider than the box', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, 'W'.repeat(60) + ' ' + 'i'.repeat(200)], ['ERROR']]),
        one('a validator', 'player', 'pP', [['PUSH_CONSTANT_INT', -1], ['COORDX']]),
        one('a validator, secondary operand', 'player', 'pP', [['PUSH_CONSTANT_INT', -1], ['COORDX', 1]]),
        one('a core opcode with an operand has no dot', 'player', 'pP', [['PUSH_VARS', 60000]]),
        one('a missing pointer', 'player', 'p', [['PUSH_CONSTANT_INT', 1], ['P_DELAY']]),
        one('a missing pointer, secondary', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, 'hi'], ['MES', 1]]),
        one('an operand past the pointer list', 'player', 'pPn', [['NPC_COORD', 2]]),
        one('a null active entity', 'player', 'pP', [['LOC_COORD']]),
        one('a type error of the engine', 'player', 'pP', [['PUSH_CONSTANT_INT', 3], ['PUSH_CONSTANT_INT', 0], ['SPLIT_GET']]),
        { ...one('a protected varp', 'player', 'p', [['PUSH_CONSTANT_INT', 1], ['POP_VARP', varp.id]]), varp: { id: varp.id, name: varp.debugname, protect: true } },
        { ...one('a protected varp, secondary', 'player', 'pq', [['PUSH_CONSTANT_INT', 1], ['POP_VARP', varp.id | 0x10000]]), varp: { id: varp.id, name: varp.debugname, protect: true } },
        one('no secondary player for a varp', 'player', 'pP', [['PUSH_VARP', 0x10000]]),
        one('unimplemented', 'player', 'pP', [['DEFINE_ARRAY', 1]]),
        one('no such proc', 'player', 'pP', [['GOSUB_WITH_PARAMS', 999999]]),
        // --- the line of the backtrace
        one('no line table', 'player', 'pP', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']], { pcs: [], lines: [] }),
        one('the line of the first instruction', 'player', 'pP', [['ERROR']]),
        one('the line of the last entry', 'player', 'pP', [['PUSH_CONSTANT_INT', 5], ['POP_INT_DISCARD'], ['PUSH_CONSTANT_INT', 5], ['POP_INT_DISCARD'], ['ERROR']]),
        one('a line table that starts late', 'player', 'pP', [['ERROR']], { pcs: [3, 6], lines: [20, 21] }),
        // --- who is told
        one('started on an npc', 'npc', 'n', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']]),
        one('started on nothing', 'none', '', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']]),
        one('started on nothing, a player bound', 'none', 'pP', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR']]),
        // --- the frames of the backtrace
        {
            name: 'three procs deep',
            self: 'player',
            setup: 'pP',
            scripts: [
                { id: A, name: '[proc,a]', file: 'a.rs2', ops: [['PUSH_CONSTANT_INT', 1], ['GOSUB_WITH_PARAMS', B], ['RETURN']], pcs: [0, 1], lines: [3, 4] },
                { id: B, name: '[proc,b]', file: 'b.rs2', ops: [['GOSUB_WITH_PARAMS', C], ['RETURN']], pcs: [0], lines: [30], ints: 1 },
                { id: C, name: '[proc,c]', file: 'dir.c.rs2', ops: [['PUSH_CONSTANT_STRING', 0, 'deep'], ['ERROR']], pcs: [0, 1], lines: [7, 8] }
            ]
        },
        {
            name: 'an error after a proc has returned',
            self: 'player',
            setup: 'pP',
            scripts: [
                { id: A, name: '[proc,a]', file: 'a.rs2', ops: [['GOSUB_WITH_PARAMS', B], ['PUSH_CONSTANT_STRING', 0, 'back'], ['ERROR']], pcs: [0, 1], lines: [3, 4] },
                { id: B, name: '[proc,b]', file: 'b.rs2', ops: [['RETURN']], pcs: [0], lines: [30] }
            ]
        },
        {
            name: 'an error behind a jump',
            self: 'player',
            setup: 'pP',
            scripts: [
                { id: A, name: '[proc,a]', file: 'a.rs2', ops: [['JUMP_WITH_PARAMS', B], ['RETURN']], pcs: [0], lines: [3] },
                { id: B, name: '[label,b]', file: 'b.rs2', ops: [['PUSH_CONSTANT_STRING', 0, 'jumped'], ['ERROR']], pcs: [0], lines: [30] }
            ]
        },
        {
            name: 'gosub, jump, gosub',
            self: 'player',
            setup: 'pP',
            scripts: [
                { id: A, name: '[proc,a]', file: 'a.rs2', ops: [['GOSUB_WITH_PARAMS', B], ['RETURN']], pcs: [0], lines: [3] },
                { id: B, name: '[proc,b]', file: 'b.rs2', ops: [['JUMP_WITH_PARAMS', C], ['RETURN']], pcs: [0], lines: [30] },
                { id: C, name: '[label,c]', file: 'c.rs2', ops: [['GOSUB_WITH_PARAMS', D], ['RETURN']], pcs: [0], lines: [300] },
                { id: D, name: '[proc,d]', file: 'd.rs2', ops: [['PUSH_CONSTANT_STRING', 0, 'far'], ['ERROR']], pcs: [0], lines: [3000] }
            ]
        },
        {
            name: 'a label that jumps to itself three times',
            self: 'player',
            setup: 'pP',
            scripts: [
                { id: A, name: '[proc,a]', file: 'a.rs2', ops: [['PUSH_CONSTANT_INT', 0], ['JUMP_WITH_PARAMS', B]], pcs: [0], lines: [3] },
                {
                    id: B,
                    name: '[label,b]',
                    file: 'b.rs2',
                    // if ($n < 3) @b($n + 1); error
                    ops: [['PUSH_INT_LOCAL', 0], ['PUSH_CONSTANT_INT', 3], ['BRANCH_LESS_THAN', 2], ['PUSH_CONSTANT_STRING', 0, 'round'], ['ERROR'], ['PUSH_INT_LOCAL', 0], ['PUSH_CONSTANT_INT', 1], ['ADD'], ['JUMP_WITH_PARAMS', B]],
                    pcs: [0, 3, 5],
                    lines: [30, 31, 32],
                    ints: 1
                }
            ]
        },
        {
            name: 'a proc that calls itself until the stack is full',
            self: 'player',
            setup: 'pP',
            scripts: [{ id: A, name: '[proc,a]', file: 'a.rs2', ops: [['GOSUB_WITH_PARAMS', A], ['RETURN']], pcs: [0], lines: [3] }]
        },
        {
            name: 'a finished script',
            self: 'player',
            setup: 'pP',
            scripts: [{ id: A, name: '[proc,a]', file: 'a.rs2', ops: [['PUSH_CONSTANT_INT', 5], ['POP_INT_DISCARD'], ['RETURN']], pcs: [0], lines: [3] }]
        }
    ];
    const out = [
        '# ScriptRunner.execute of Engine-TS e1dea19f (the rev-225 pin), RUN under bun by',
        '# testdata/ts225gen (runner.mts). One line per case, tab-separated:',
        '#',
        '#   name   the case (JSON)   what happened (JSON)',
        '#',
        '# The case: "scripts", each {id, name, file, ops, pcs, lines, ints, strs, il, sl}',
        '# — ops are [command, int operand, string operand], "#N" a command by number;',
        '# pcs/lines the line table; ints/strs the arguments it takes — the first of',
        '# which is started on "self" (player, npc, none) with "setup" bound (p P q Q n,',
        '# as in the handler vectors).',
        '# What happened: "exec" the execution state returned, "script" and "pc" where',
        '# the state stopped, "opcount", "wrapped" every string given to',
        '# Player.wrappedMessageGame, "sent" every string that reached',
        '# Player.messageGame (one MESSAGE_GAME each: the split at 456 pixels of font',
        '# 1), "console" every console.error line ("printError <text>" for a line of',
        "# the engine's logger, whose time stamp is left out), \"at\" the line of the",
        '# reference that threw.',
        '#',
        '# "#name N NAME": ScriptOpcodeNameMap, the name the catch puts in front of the',
        '# message for opcode N. "#handlers N N ...": the opcodes ScriptRunner.HANDLERS has a',
        '# handler for; any other is "Unhandled command".',
        '# "#font1 W W ...": the advance of each character code in font 1, which the split uses.'
    ];
    for (const [op, name] of [...ScriptOpcodeNameMap.entries()].sort((a, b) => a[0] - b[0])) out.push(`#name ${op} ${name}`);
    out.push('#handlers ' + Object.keys((ScriptRunner as any).HANDLERS).map(Number).sort((a, b) => a - b).join(' '));
    out.push('#font1 ' + Array.from((FontType.get(1) as any).drawWidth).join(' '));
    for (const c of cases) out.push(run(c));
    fs.writeFileSync(`${dir}/ts225_runner_vectors.txt`, out.join('\n') + '\n');
    console.log(`ts225_runner_vectors.txt: ${cases.length} cases`);
}
