// ObjOps and InvOps: the commands on ground objs and on inventories.
//
// Unlike the other suites these lines record ORDER and WORDS, not effects:
// which of a handler's pops, validators, early returns, protected-access test
// and player read comes first, and what the reference throws there.
import fs from 'fs';

import ObjOps from '#/engine/script/handlers/ObjOps.js';
import InvOps from '#/engine/script/handlers/InvOps.js';
import { W, ScriptOpcode, ScriptState, ScriptFile, ScriptPointer, Obj, EntityLifeCycle, CoordGrid, Environment, mkPlayer } from './harness.mts';
import * as C from './cfgs.mts';

// COMMAND, then one argument list per case ("-" = no arguments; a trailing
// "@" binds an active_obj). Tokens are explained in the file's header.
const CASES = `
INV_ALLSTOCK P R S X N
INV_SIZE P R S X N
INV_DEBUGNAME P R S X N
INV_STOCKBASE P,G R,G S,G X,G N,G P,D P,X P,N R,X
INV_ADD P,G,1 R,G,1 S,G,1 X,G,1 N,G,1 P,D,1 P,X,1 P,N,1 P,G,0 P,G,N R,X,1 R,D,1 P,D,0
INV_CHANGESLOT P,G,G,1 R,G,G,1 S,G,G,1 X,G,G,1 N,G,G,1 P,D,G,1 P,X,G,1 P,N,G,1 P,G,D,1 P,G,X,1 P,G,N,1 P,G,G,0 P,G,G,N R,X,G,1 R,G,X,1
INV_CLEAR P R S X N
INV_DEL P,G,1 R,G,1 S,G,1 X,G,1 N,G,1 P,D,1 P,X,1 P,N,1 P,G,0 P,G,N R,X,1
INV_DELSLOT P,0 R,0 S,0 X,0 N,0 P,N P,99
INV_DROPITEM P,C,G,1,100 R,C,G,1,100 S,C,G,1,100 X,C,G,1,100 N,C,G,1,100 P,N,G,1,100 P,C,D,1,100 P,C,X,1,100 P,C,N,1,100 P,C,G,0,100 P,C,G,N,100 P,C,G,1,0 P,C,G,1,N R,C,X,1,100
INV_DROPITEM_DELAYED P,C,G,1,100,5 R,C,G,1,100,5 S,C,G,1,100,5 X,C,G,1,100,5 N,C,G,1,100,5 P,N,G,1,100,5 P,C,D,1,100,5 P,C,X,1,100,5 P,C,N,1,100,5 P,C,G,0,100,5 P,C,G,N,100,5 P,C,G,1,0,5 P,C,G,1,N,5 P,C,G,1,100,0 P,C,G,1,100,N R,C,X,1,100,5
INV_DROPSLOT P,C,0,100 R,C,0,100 S,C,0,100 X,C,0,100 N,C,0,100 P,N,0,100 P,C,N,100 P,C,0,0 P,C,0,N P,C,99,100
INV_FREESPACE P R S X N
INV_GETNUM P,0 R,0 S,0 X,0 N,0 P,N P,99
INV_GETOBJ P,0 R,0 S,0 X,0 N,0 P,N P,99
INV_ITEMSPACE P,G,1,1 R,G,1,1 S,G,1,1 X,G,1,1 N,G,1,1 P,D,1,1 P,X,1,1 P,N,1,1 P,G,0,1 P,G,N,1 P,G,1,0 P,G,1,N R,X,1,1 X,X,0,1 P,G,1,9999
INV_ITEMSPACE2 P,G,1,1 R,G,1,1 S,G,1,1 X,G,1,1 N,G,1,1 P,D,1,1 P,X,1,1 P,N,1,1 P,G,0,1 P,G,N,1 P,G,1,0 P,G,1,N R,X,1,1 X,X,0,1
INV_MOVEFROMSLOT P,P,0 R,P,0 S,P,0 X,P,0 N,P,0 P,R,0 P,S,0 P,X,0 P,N,0 P,P,N S,R,0
INV_MOVETOSLOT P,P,0,0 R,P,0,0 S,P,0,0 X,P,0,0 N,P,0,0 P,R,0,0 P,S,0,0 P,X,0,0 P,N,0,0 P,P,N,0 P,P,0,N S,R,0,0
BOTH_MOVEINV P,P R,P S,P X,P N,P P,R P,S P,X P,N
INV_MOVEITEM P,P,G,1 R,P,G,1 S,P,G,1 X,P,G,1 N,P,G,1 P,R,G,1 P,S,G,1 P,X,G,1 P,N,G,1 P,P,D,1 P,P,X,1 P,P,N,1 P,P,G,0 P,P,G,N R,R,X,1 S,R,G,1
INV_MOVEITEM_CERT P,P,G,1 R,P,G,1 S,P,G,1 X,P,G,1 N,P,G,1 P,R,G,1 P,S,G,1 P,X,G,1 P,N,G,1 P,P,D,1 P,P,X,1 P,P,N,1 P,P,G,0 P,P,G,N R,R,X,1
INV_MOVEITEM_UNCERT P,P,G,1 R,P,G,1 S,P,G,1 X,P,G,1 N,P,G,1 P,R,G,1 P,S,G,1 P,X,G,1 P,N,G,1 P,P,D,1 P,P,X,1 P,P,N,1 P,P,G,0 P,P,G,N R,R,X,1
INV_SETSLOT P,0,G,1 R,0,G,1 S,0,G,1 X,0,G,1 N,0,G,1 P,N,G,1 P,0,D,1 P,0,X,1 P,0,N,1 P,0,G,0 P,0,G,N R,0,X,1 R,0,D,1 P,99,G,1
INV_TOTAL P,G R,G S,G X,G N,G P,D P,X P,N R,X X,N
INV_TOTALCAT P,0 R,0 S,0 X,0 N,0 P,N P,99999
INV_TRANSMIT P,100 R,100 S,100 X,100 N,100 P,0 P,N
INVOTHER_TRANSMIT 7,P,100 0,P,100 N,P,100 7,R,100 7,S,100 7,X,100 7,N,100 7,P,0 7,P,N
INV_STOPTRANSMIT 100 0 N
BOTH_DROPSLOT P,C,0,100 R,C,0,100 S,C,0,100 X,C,0,100 N,C,0,100 P,N,0,100 P,C,N,100 P,C,0,0 P,C,0,N P,C,99,100
INV_DROPALL P,C,100 R,C,100 S,C,100 X,C,100 N,C,100 P,N,100 P,C,0 P,C,N
INV_TOTALPARAM P,A R,A S,A X,A N,A P,X
INV_TOTALPARAM_STACK P,A R,A S,A X,A N,A P,X
OBJ_ADD C,G,1,100 C,G,1,100@ C,N,1,100 C,N,1,100@ C,G,N,100 C,G,N,100@ N,N,N,N N,N,N,N@ C,X,1,100 C,X,1,100@ C,G,0,100 C,G,0,100@ N,G,1,100 N,G,1,100@ C,D,1,100 C,D,1,100@ C,G,1,N C,G,1,N@ C,D,N,100 C,D,N,100@ C,X,N,100 C,X,N,100@
OBJ_ADDALL C,G,1,100 C,G,1,100@ C,N,1,100 C,N,1,100@ C,G,N,100 C,G,N,100@ N,N,N,N N,N,N,N@ C,X,1,100 C,X,1,100@ C,G,0,100 C,G,0,100@ N,G,1,100 N,G,1,100@ C,D,1,100 C,D,1,100@ C,G,1,N C,G,1,N@ C,D,N,100 C,D,N,100@ C,X,N,100 C,X,N,100@
OBJ_PARAM A A@ X X@
OBJ_NAME - -@
OBJ_DEL - -@
OBJ_COUNT - -@
OBJ_TYPE - -@
OBJ_COORD - -@
OBJ_TAKEITEM P P@ R R@ X X@
OBJ_FIND C,G C,G@ C,X C,X@ N,G N,G@ N,X N,X@
OBJ_FINDALLZONE C C@ N N@
OBJ_FINDNEXT - -@
`;

// ran again with Environment.NODE_MEMBERS = false
const FREE_WORLD = ['OBJ_ADD C,M,1,100', 'OBJ_ADDALL C,M,1,100'];

// With an obj in the inventory — only then does INV_TOTALPARAM look at its
// param; run with active_player bound.
const HELD = ['INV_TOTALPARAM P,X', 'INV_TOTALPARAM P,N', 'INV_TOTALPARAM P,A', 'INV_TOTALPARAM_STACK P,X', 'INV_TOTALPARAM_STACK P,A'];

// With an obj the pack does not have in slot 0: a save can be older than the
// pack, the server does not check the ids it loads, and ObjType.get gives
// undefined for such an id. Run with both players bound; the second list has
// the obj in the second player's P.
const BADOBJ = [
    'INV_DROPSLOT P,C,0,100', 'INV_DROPALL P,C,100', 'INV_GETOBJ P,0', 'INV_GETNUM P,0', 'INV_MOVEFROMSLOT P,S,0', 'INV_MOVETOSLOT P,S,0,0', 'INV_DELSLOT P,0', 'INV_CLEAR P',
    'INV_TOTALCAT P,0', 'INV_TOTALPARAM P,A', 'INV_TOTALPARAM P,X', 'INV_TOTALPARAM_STACK P,A', 'BOTH_MOVEINV P,S', 'BOTH_DROPSLOT P,C,0,100', 'INV_CHANGESLOT P,G,G,1', 'INV_FREESPACE P',
    'INV_DROPSLOT R,C,0,100', 'INV_DROPALL R,C,100', 'INV_MOVEFROMSLOT R,P,0', 'BOTH_MOVEINV R,S', 'BOTH_DROPSLOT R,C,0,100'
];
const BADOBJ2 = ['BOTH_MOVEINV P,S', 'BOTH_MOVEINV P,P'];

const MODES: [string, string][] = [
    ['none', 'no player, no protected access'],
    ['player', 'active_player, no protected access'],
    ['protected', 'active_player with protected access'],
    ['both', 'active_player and active_player2, both protected'],
    ['both-primary', 'active_player and active_player2, only active_player protected'],
    ['both-secondary', 'active_player and active_player2, only active_player2 protected']
];

function classOf(msg: string): string {
    // checkedHandler(ActivePlayer, ...), which wraps the inv commands at this pin
    if (/^Required pointer: ActivePlayer/.test(msg)) return 'player';
    if (/null active_player|player is null/.test(msg)) return 'player';
    if (/null active_obj/.test(msg)) return 'activeobj';
    if (/requires protected access/.test(msg)) return 'protect';
    if (/dummyitem in non-dummyinv|attempted to add dummy item/.test(msg)) return 'dummy';
    let m = /An input for an? (\w+) type was not valid/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    m = /An input for an? (\w+) was out of range/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    if (/input number was null/.test(msg)) return 'null';
    if (/[$]count is out of range/.test(msg)) return 'size';
    if (/Invalid (from |to )?slot/.test(msg)) return 'slot';
    if (/[$]slot is empty|Invalid from obj was null/.test(msg)) return 'empty';
    if (/Invalid inventory type/.test(msg)) return 'noinv';
    if (/inv is null/.test(msg)) return 'invnull';
    return 'other';
}

export function objInvOps(dir: string) {
    const handlers: any = { ...ObjOps, ...InvOps };
    const P = C.InvType.get(0);
    const R = C.InvType.get(94);
    const S = C.InvType.get(1);
    const G = C.ObjType.get(114);
    const D = C.ObjType.get(79);
    const M = C.ObjType.get(3);
    const A = C.ParamType.get(1);
    if (P.protect || P.scope === C.InvType.SCOPE_SHARED || !R.protect || R.scope === C.InvType.SCOPE_SHARED || S.scope !== C.InvType.SCOPE_SHARED) throw new Error('inv fixtures');
    if (!G.stackable || G.dummyitem || !D.dummyitem || !M.members || A.isString()) throw new Error('obj fixtures');
    const coord = CoordGrid.packCoord(0, 3200, 3200);
    const TOK: Record<string, number> = { P: P.id, R: R.id, S: S.id, G: G.id, D: D.id, M: M.id, C: coord, A: A.id, X: 99999, N: -1 };

    // the world is asked, not changed
    W.addObj = () => {};
    W.removeObj = () => {};
    W.getObj = () => null;

    const run = (mode: string, op: string, args: string, bound: string): string => {
        const opcode = (ScriptOpcode as any)[op];
        if (opcode === undefined || !handlers[opcode]) throw new Error('no handler ' + op);
        const script = new ScriptFile(900000);
        script.opcodes = [opcode];
        script.intOperands = [0];
        script.stringOperands = [''];
        const state: any = new ScriptState(script);
        state.pc = 0;
        // inventories start empty: the shared one too, whose type would stock it
        W.invs.clear();
        W.getInventory(S.id).removeAll();
        if (mode !== 'none') {
            state._activePlayer = mkPlayer(1);
            state.pointerAdd(ScriptPointer.ActivePlayer);
            if (mode === 'protected' || mode === 'both' || mode === 'both-primary') state.pointerAdd(ScriptPointer.ProtectedActivePlayer);
            if (mode.startsWith('both')) {
                state._activePlayer2 = mkPlayer(2);
                state.pointerAdd(ScriptPointer.ActivePlayer2);
                if (mode !== 'both-primary') state.pointerAdd(ScriptPointer.ProtectedActivePlayer2);
            }
        }
        if (bound === 'held') state._activePlayer.invAdd(P.id, G.id, 3);
        if (bound === 'badobj') for (const inv of [P, R]) state._activePlayer.getInventory(inv.id).set(0, { id: 99999, count: 2 });
        if (bound === 'badobj2') state._activePlayer2.getInventory(P.id).set(0, { id: 99999, count: 2 });
        if (bound === 'obj') {
            const o: any = new Obj(0, 3200, 3200, EntityLifeCycle.DESPAWN, G.id, 3);
            o.isActive = true;
            state._activeObj = o;
            state.pointerAdd(ScriptPointer.ActiveObj);
        }
        for (const a of args === '-' ? [] : args.split(',')) state.pushInt(a in TOK ? TOK[a] : parseInt(a));
        let outcome: string;
        let message = '';
        try {
            handlers[opcode](state);
            outcome = 'ok';
            if (mode === 'none') {
                // the handler's own pops have happened: what is left is what it pushed
                const left: string[] = state.intStack.slice(0, state.isp).map((v: number) => (v === G.id ? 'G' : String(v)));
                for (let i = 0; i < state.ssp; i++) left.push('str');
                outcome += '[' + left.join(' ') + ']';
            }
        } catch (e: any) {
            message = String(e?.message ?? e);
            outcome = e instanceof TypeError ? 'typeerror' : classOf(message);
        }
        if (message.includes('|') || message.includes(String.fromCharCode(10))) throw new Error('separator in message: ' + message);
        const row = [op, args === '-' ? '' : args, bound, outcome, message];
        if (bound.startsWith('badobj')) {
            // what is left of obj 99999: the player's P and R, the second player's P and R, S
            const held = (inv: any) => inv.items.reduce((n: number, i: any) => n + (i && i.id === 99999 ? i.count : 0), 0);
            const p = [state._activePlayer, state._activePlayer2];
            row.push([...p.flatMap((x: any) => [P, R].map(i => held(x.getInventory(i.id)))), held(W.getInventory(S.id))].join(','));
        }
        return row.join('|');
    };

    const NL = String.fromCharCode(10);
    const out: string[] = [
        '# What the obj / inv command handlers of Engine-TS 2e3bcf43 do with each',
        '# input. Every line is one call of the real handler (ObjOps.ts / InvOps.ts)',
        '# on a real ScriptState, RUN under bun at the pin, World.addObj / removeObj /',
        '# getObj stubbed:',
        '#',
        '#   COMMAND|arguments in popInts order|fixture|outcome|thrown message',
        '#',
        '# fixture: obj — an active_obj is bound; held — the player\'s inv P holds 3',
        '# of G; badobj — slot 0 of the player\'s invs P and R holds 2 of obj 99999,',
        '# which no config has; badobj2 — slot 0 of the second player\'s P does;',
        '# - — none of these. A badobj row ends with one more field: how many of',
        '# obj 99999 are left in the player\'s P and R, the second player\'s P and R,',
        '# and S.',
        '#',
        '# The sections differ in what is bound to the state:',
        ...MODES.map(([m, d]) => `#   mode ${m.padEnd(15)}${d}`),
        '# and, inside each, the lines after "world members false" ran with',
        '# Environment.NODE_MEMBERS = false.',
        '#',
        '# Argument tokens ("#tok" lines: the id, and the debugname the messages',
        '# print): P an inv with protect=no, R an inv with protect=yes, S a shared',
        '# inv (protect=yes), G a stackable obj, D a dummyitem obj, M a members obj,',
        '# C a valid coord, A an int param, X an id with no config (99999), N -1,',
        '# anything else the number itself. Inventories start empty.',
        '#',
        '# Outcome: ok — in mode none followed by [ints left on the stack, G for the',
        '# obj id; "str" per string] — or the class of what was thrown, whose message',
        '# is the last field, word for word:',
        '#   player     "Required pointer: ActivePlayer, current: ..." (the',
        '#              checkedHandler(ActivePlayer, ...) wrapper of the inv commands,',
        '#              ScriptPointer.ts:47-56), "Attempt to access null active_player"',
        '#              (the getter, for the obj commands) / "player is null"',
        '#   activeobj  "Attempt to access null active_obj"',
        '#   protect    "... requires protected access ..."',
        '#   dummy      "dummyitem in non-dummyinv" / "attempted to add dummy item"',
        '#   bad:<v>    the <v> validator rejected an input',
        '#   null       "An input number was null(-1)."',
        '#   size       "$count is out of range"',
        '#   slot       "... Invalid slot ..." (also from / to slot)',
        '#   empty      "$slot is empty" / "Invalid from obj was null ..."',
        '#   noinv      "invTotalParam: Invalid inventory type"',
        '#   typeerror  a TypeError of the JavaScript engine itself',
        ...[['P', P], ['R', R], ['S', S], ['G', G], ['D', D], ['M', M], ['A', A]].map(([t, c]: any) => `#tok ${t} ${c.id} ${c.debugname}`)
    ];
    const rows: [string, string, boolean][] = [];
    for (const line of CASES.trim().split(NL)) {
        const [op, ...items] = line.split(' ');
        for (const it of items) rows.push([op, it.replace('@', ''), it.endsWith('@')]);
    }
    let n = 0;
    for (const [mode] of MODES) {
        out.push('# mode ' + mode);
        (Environment as any).NODE_MEMBERS = true;
        for (const [op, args, withObj] of rows) {
            out.push(run(mode, op, args, withObj ? 'obj' : '-'));
            n++;
        }
        const more: [string, string[]][] = mode === 'player' ? [['held', HELD]] : mode === 'both' ? [['badobj', BADOBJ], ['badobj2', BADOBJ2]] : [];
        for (const [bound, list] of more) {
            for (const c of list) {
                const [op, args] = c.split(' ');
                out.push(run(mode, op, args, bound));
                n++;
            }
        }
        out.push('# world members false');
        (Environment as any).NODE_MEMBERS = false;
        for (const c of FREE_WORLD) {
            const [op, args] = c.split(' ');
            out.push(run(mode, op, args, '-'));
            n++;
        }
        (Environment as any).NODE_MEMBERS = true;
    }
    const done = new Set(rows.map(r => r[0]));
    const miss = Object.keys(handlers)
        .map(k => (ScriptOpcode as any)[Number(k)])
        .filter(name => !done.has(name));
    if (miss.length) throw new Error('ObjOps/InvOps: no cases for ' + miss.join(', '));
    fs.writeFileSync(`${dir}/ts254_objinv_vectors.txt`, out.join(NL) + NL);
    console.log(`ts254_objinv_vectors.txt: ${n} calls, ${Object.keys(handlers).length} opcodes`);
}
