// What ScriptRunner.execute does with a script that throws: the message it
// ends up with, what it sends the player the script was started on, and what
// it prints. Each case is a few hand-made scripts run through the real
// ScriptRunner.init / ScriptRunner.execute of the pin; one JSON object per
// line goes to ts244_runner_errors.txt:
//
//   name     the case
//   self     who the script is started on: "player", "npc" or "none"
//   scripts  the scripts, the first one is run: id, name, path (the source
//            file path of the script's info), pcs / lines (its line table),
//            ops: [opcode name or number, int operand, string operand]
//   exec     state.execution afterwards
//   pc       state.pc afterwards
//   sent     the arguments of the player's wrappedMessageGame calls, in order
//   wrapped  the MESSAGE_GAME lines those became (font p12, 456 pixels)
//   quiet    the MESSAGE_GAME lines of the same run on a node without debug
//   log      what printError was given
import fs from 'fs';

import ScriptRunner from '#/engine/script/ScriptRunner.js';
import { World, W, ScriptOpcode, ScriptFile, ScriptProvider, Npc, EntityLifeCycle, Environment, mkPlayer } from './harness.mts';

type Op = [string | number, number, string?];
interface Script {
    id: number;
    name: string;
    path: string;
    pcs?: number[];
    lines?: number[];
    ops: Op[];
}
interface Case {
    name: string;
    self: 'player' | 'npc' | 'none';
    scripts: Script[];
}

const A = 900001;
const B = 900002;
const C = 900003;
const one = (name: string, ops: Op[], self: Case['self'] = 'player'): Case => ({ name, self, scripts: [{ id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0], lines: [3], ops }] });
// REVISION-SPECIFIC (aade159f): a shared variable that holds an int,
// elena_pipe_used; the first ones, duel1 to duel10, are strings.
const COUNT = 10;
const LONG = 'the quick brown fox jumps over the lazy dog and keeps on running through the fields until the sun goes down behind the hills of the far country';

const CASES: Case[] = [
    one('a command throws', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 0], ['RETURN', 0]]),
    one('a validator throws', [['PUSH_CONSTANT_INT', 99999], ['OC_NAME', 0], ['RETURN', 0]]),
    one('a secondary command throws: the dot', [['PUSH_CONSTANT_STRING', 0, 'x'], ['MES', 1], ['RETURN', 0]], 'none'),
    one('a secondary var: the dot comes from bit 16', [['PUSH_CONSTANT_INT', 1], ['POP_VARP', (1 << 16) | 0], ['RETURN', 0]]),
    one('a primary var with a large id: no dot', [['PUSH_VARN', 3], ['RETURN', 0]]),
    one('a core opcode with an operand: no dot', [['DEFINE_ARRAY', 7], ['RETURN', 0]]),
    one('an opcode nobody handles', [[9999, 0], ['RETURN', 0]]),
    one('an opcode nobody handles, with an operand', [[9999, 1], ['RETURN', 0]]),
    one('running off the end', [['PUSH_CONSTANT_INT', 1]]),
    one('a branch past the end', [['BRANCH', 100], ['RETURN', 0]]),
    one('a branch before the start', [['BRANCH', -5], ['RETURN', 0]]),
    one('a loop that never ends', [['BRANCH', -1], ['RETURN', 0]]),
    one('a three-instruction loop that never ends', [['PUSH_CONSTANT_INT', 5], ['POP_INT_DISCARD', 0], ['BRANCH', -3], ['RETURN', 0]]),
    one('a five-instruction loop: the limit is reached on its first instruction', [['PUSH_CONSTANT_INT', 5], ['POP_INT_DISCARD', 0], ['PUSH_CONSTANT_INT', 6], ['POP_INT_DISCARD', 0], ['BRANCH', -5], ['RETURN', 0]]),
    one('... of a secondary command', [['MAP_CLOCK', 1], ['POP_INT_DISCARD', 0], ['PUSH_CONSTANT_INT', 6], ['POP_INT_DISCARD', 0], ['BRANCH', -5], ['RETURN', 0]]),
    one('a missing proc', [['GOSUB_WITH_PARAMS', 999999], ['RETURN', 0]]),
    one('a long message is wrapped', [['PUSH_CONSTANT_STRING', 0, LONG], ['ERROR', 0], ['RETURN', 0]]),
    one('a message with a word wider than the box', [['PUSH_CONSTANT_STRING', 0, 'x'.repeat(260)], ['ERROR', 0], ['RETURN', 0]]),
    one('a command the reference has no handler for', [['LC_OP', 0], ['RETURN', 0]]),
    one('OC_IOP has none either', [['OC_IOP', 0], ['RETURN', 0]]),
    one('nor has OC_OP, here with an operand', [['OC_OP', 1], ['RETURN', 0]]),
    one('an npc script', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 0], ['RETURN', 0]], 'npc'),
    one('a script of nobody', [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 0], ['RETURN', 0]], 'none'),
    {
        name: 'the file is the base name of the path',
        self: 'player',
        scripts: [{ id: A, name: '[proc,deep]', path: 'scripts/some dir/deep file.rs2', pcs: [0, 1, 2], lines: [10, 11, 12], ops: [['PUSH_CONSTANT_STRING', 0, 'boom'], ['ERROR', 0], ['RETURN', 0]] }]
    },
    {
        name: 'gosub, gosub: three frames',
        self: 'player',
        scripts: [
            { id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0, 1], lines: [3, 4], ops: [['GOSUB_WITH_PARAMS', B], ['RETURN', 0]] },
            { id: B, name: '[proc,b]', path: 'b.rs2', pcs: [0, 1, 2], lines: [7, 8, 9], ops: [['PUSH_CONSTANT_INT', 1], ['GOSUB_WITH_PARAMS', C], ['RETURN', 0]] },
            { id: C, name: '[proc,c]', path: 'c.rs2', pcs: [0, 2], lines: [20, 21], ops: [['PUSH_CONSTANT_STRING', 0, 'deep'], ['ERROR', 0], ['RETURN', 0]] }
        ]
    },
    {
        name: 'gosub, jump: the jump leaves its frame in the backtrace',
        self: 'player',
        scripts: [
            { id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0, 1], lines: [3, 4], ops: [['GOSUB_WITH_PARAMS', B], ['RETURN', 0]] },
            { id: B, name: '[proc,b]', path: 'b.rs2', pcs: [0, 1, 2], lines: [7, 8, 9], ops: [['PUSH_CONSTANT_INT', 1], ['JUMP_WITH_PARAMS', C], ['RETURN', 0]] },
            { id: C, name: '[label,c]', path: 'c.rs2', pcs: [0, 2], lines: [20, 21], ops: [['PUSH_CONSTANT_STRING', 0, 'jumped'], ['ERROR', 0], ['RETURN', 0]] }
        ]
    },
    {
        name: 'a return drops the frame',
        self: 'player',
        scripts: [
            { id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0, 1, 2], lines: [3, 4, 5], ops: [['GOSUB_WITH_PARAMS', B], ['PUSH_CONSTANT_STRING', 0, 'back'], ['ERROR', 0], ['RETURN', 0]] },
            { id: B, name: '[proc,b]', path: 'b.rs2', pcs: [0], lines: [7], ops: [['RETURN', 0]] }
        ]
    },
    {
        name: 'jump, then gosub and return, then throw',
        self: 'player',
        scripts: [
            { id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0, 1], lines: [3, 4], ops: [['JUMP_WITH_PARAMS', B], ['RETURN', 0]] },
            { id: B, name: '[label,b]', path: 'b.rs2', pcs: [0, 1, 2], lines: [7, 8, 9], ops: [['GOSUB_WITH_PARAMS', C], ['PUSH_CONSTANT_STRING', 0, 'after'], ['ERROR', 0], ['RETURN', 0]] },
            { id: C, name: '[proc,c]', path: 'c.rs2', pcs: [0], lines: [20], ops: [['RETURN', 0]] }
        ]
    },
    {
        name: 'a label that jumps to itself three times, then throws',
        self: 'player',
        scripts: [
            {
                id: A,
                name: '[label,a]',
                path: 'a.rs2',
                pcs: [0, 3, 5],
                lines: [3, 4, 5],
                // if (%count < 3) { %count++; @a } else error
                ops: [['PUSH_VARS', COUNT], ['PUSH_CONSTANT_INT', 3], ['BRANCH_LESS_THAN', 2], ['PUSH_CONSTANT_STRING', 0, 'done'], ['ERROR', 0], ['PUSH_VARS', COUNT], ['PUSH_CONSTANT_INT', 1], ['ADD', 0], ['POP_VARS', COUNT], ['JUMP_WITH_PARAMS', A], ['RETURN', 0]]
            }
        ]
    },
    {
        name: 'a proc that calls itself until the frames run out',
        self: 'player',
        scripts: [{ id: A, name: '[proc,a]', path: 'a.rs2', pcs: [0, 1], lines: [3, 4], ops: [['GOSUB_WITH_PARAMS', A], ['RETURN', 0]] }]
    }
];

const EXEC: Record<number, string> = { [-1]: 'ABORTED', 0: 'RUNNING', 1: 'FINISHED', 2: 'SUSPENDED', 3: 'PAUSEBUTTON', 4: 'COUNTDIALOG', 5: 'NPC_SUSPENDED', 6: 'WORLD_SUSPENDED' };

export function runnerErrors(dir: string) {
    const out: string[] = [];
    const scripts: any[] = (ScriptProvider as any).scripts;
    for (const c of CASES) {
        const files: ScriptFile[] = [];
        for (const s of c.scripts) {
            const f: any = new ScriptFile(s.id);
            f.info.scriptName = s.name;
            f.info.sourceFilePath = s.path;
            f.info.pcs = s.pcs ?? [];
            f.info.lines = s.lines ?? [];
            f.opcodes = s.ops.map(o => (typeof o[0] === 'number' ? o[0] : (ScriptOpcode as any)[o[0]]));
            if (f.opcodes.some((o: any) => o === undefined)) throw new Error('no opcode in ' + c.name);
            // a string operand is an index into the strings (ScriptFile.decode @6a3536c5)
            f.stringOperands = s.ops.filter(o => o[2] !== undefined).map(o => o[2]);
            let strs = 0;
            f.intOperands = s.ops.map(o => (o[2] !== undefined ? strs++ : o[1]));
            scripts[s.id] = f;
            files.push(f);
        }
        const run = (debug: boolean) => {
            World.vars.fill(0);
            Environment.node.debug = debug;
            const sent: string[] = [];
            const wrapped: string[] = [];
            let self: any = null;
            if (c.self === 'player') {
                self = mkPlayer(1);
                const wrap = self.wrappedMessageGame;
                self.wrappedMessageGame = function (mes: string) {
                    sent.push(mes);
                    wrap.call(this, mes);
                };
                self.messageGame = (mes: string) => wrapped.push(mes);
            } else if (c.self === 'npc') {
                self = new Npc(0, 3200, 3200, 1, 1, EntityLifeCycle.RESPAWN, 1, 0, 0 as any);
            }
            const state: any = ScriptRunner.init(files[0], self);
            const logged: string[] = [];
            const real = console.error;
            // printError hands console.error a time stamp, a level and the message
            console.error = (...a: any[]) => logged.push(String(a[2]));
            try {
                ScriptRunner.execute(state);
            } finally {
                console.error = real;
                Environment.node.debug = true;
            }
            if (logged.length !== 1) throw new Error(`${c.name}: logged ${logged.length} times`);
            return { state, sent, wrapped, log: logged[0] };
        };
        const { state, sent, wrapped, log } = run(true);
        const quiet = run(false).wrapped;
        for (const s of c.scripts) delete scripts[s.id];
        out.push(JSON.stringify({ name: c.name, self: c.self, scripts: c.scripts, exec: EXEC[state.execution], pc: state.pc, sent, wrapped, quiet, log }));
    }
    W.vars.fill(0);
    fs.writeFileSync(`${dir}/ts244_runner_errors.txt`, out.join('\n') + '\n');
    console.log(`ts244_runner_errors.txt: ${out.length} scripts`);
}
