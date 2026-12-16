// ObjOps and InvOps: the obj and inv commands.
//
// These vectors are older than the others and keep their own, shorter form
// (testdata/ts225_objinv_vectors.txt explains it): what they pin is the ORDER
// of a handler's pops, validators, early returns, protected-access test and
// player read — which of its failures comes first — and the message of every
// failure.
import fs from 'fs';

import InvOps from '#/engine/script/handlers/InvOps.js';
import ObjOps from '#/engine/script/handlers/ObjOps.js';
import InvType from '#/cache/config/InvType.js';
import ObjType from '#/cache/config/ObjType.js';
import ParamType from '#/cache/config/ParamType.js';
import CategoryType from '#/cache/config/CategoryType.js';
import { World, W, worldStub, ScriptOpcode, ScriptState, ScriptFile, ScriptPointer, Obj, EntityLifeCycle, CoordGrid, Environment, mkPlayer, noteThrow, FIX } from './harness.mts';

const handlers: any = { ...InvOps, ...ObjOps };

/** the configs the argument tokens stand for; the Go test builds the same from the "# tok" lines */
const P = 0; // an inv with protect=no
const R = 94; // an inv with protect=yes
const S = 1; // a shared inv (protect=yes)
const G = 114; // a stackable obj
const D = 79; // a dummyitem obj
const M = 3; // a members obj
const A = 1; // an int param
const TOKENS: Record<string, number> = { P, R, S, G, D, M, A, X: 99999, N: -1, C: CoordGrid.packCoord(FIX.level, FIX.x, FIX.z) };

function checkFixtures() {
    const need = (ok: boolean, what: string) => {
        if (!ok) throw new Error('objinv fixture: ' + what);
    };
    need(!InvType.get(P).protect && InvType.get(P).scope !== InvType.SCOPE_SHARED, 'inv P is protected or shared');
    need(InvType.get(R).protect && InvType.get(R).scope === InvType.SCOPE_PERM, 'inv R is not a protected permanent inv');
    need(InvType.get(P).scope === InvType.SCOPE_TEMP, 'inv P is not a temporary inv');
    need(InvType.get(S).protect && InvType.get(S).scope === InvType.SCOPE_SHARED, 'inv S is not a protected shared inv');
    need(ObjType.get(G).stackable && ObjType.get(G).dummyitem === 0 && !ObjType.get(G).members, 'obj G');
    need(ObjType.get(D).dummyitem !== 0, 'obj D is no dummyitem');
    need(ObjType.get(M).members && ObjType.get(M).dummyitem === 0, 'obj M');
    need(!ParamType.get(A).isString(), 'param A');
    need(CategoryType.count > 0, 'no category 0');
}

function classify(e: any): string {
    const msg: string = String(e?.message ?? e);
    if (/^Required pointer: /.test(msg)) return 'pointer';
    if (/null active_player|player is null/.test(msg)) return 'player';
    if (/null active_obj/.test(msg)) return 'activeobj';
    if (/requires protected access/.test(msg)) return 'protect';
    if (/dummyitem in non-dummyinv|attempted to add dummy item/.test(msg)) return 'dummy';
    let m = /An input for an? (\w+) type was not valid/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    m = /An input for an? (\w+) was out of range/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    if (/input number was null/.test(msg)) return 'null';
    if (/\$count is out of range/.test(msg)) return 'size';
    if (/Invalid (from |to )?slot/.test(msg)) return 'slot';
    if (/\$slot is empty|Invalid from obj was null/.test(msg)) return 'empty';
    if (/Invalid inventory type/.test(msg)) return 'noinv';
    if (/inv is null/.test(msg)) return 'invnull';
    if (/tried to use an old iterator/.test(msg)) return 'olditer';
    if (e instanceof TypeError) return 'typeerror';
    return 'other';
}

type Mode = 'none' | 'player' | 'protected' | 'both' | 'pair';

function run(mode: Mode, members: boolean, line: string): string {
    const [op, args, bound] = line.split('|');
    const opcode = (ScriptOpcode as any)[op];
    if (opcode === undefined || !handlers[opcode]) throw new Error('no handler ' + op);
    const script = new ScriptFile(900000);
    script.opcodes = [opcode];
    script.intOperands = [0];
    script.stringOperands = [''];
    const state: any = new ScriptState(script);
    state.pc = 0;
    W.players.fill(undefined);
    // inventories start empty: the shared one would come with its stock (Inventory.fromType)
    W.invs.clear();
    World.getInventory(S)!.removeAll();
    (Environment as any).NODE_MEMBERS = members;
    if (mode !== 'none') {
        state._activePlayer = mkPlayer(1);
        state.pointerAdd(ScriptPointer.ActivePlayer);
        W.players[1] = state._activePlayer;
        if (mode !== 'player' && mode !== 'pair') state.pointerAdd(ScriptPointer.ProtectedActivePlayer);
        if (mode === 'both' || mode === 'pair') {
            state._activePlayer2 = mkPlayer(2);
            state.pointerAdd(ScriptPointer.ActivePlayer2);
            if (mode === 'both') state.pointerAdd(ScriptPointer.ProtectedActivePlayer2);
            W.players[2] = state._activePlayer2;
        }
    }
    if (bound === 'obj') {
        state._activeObj = new Obj(FIX.level, FIX.x, FIX.z, EntityLifeCycle.DESPAWN, G, 3);
        state.pointerAdd(ScriptPointer.ActiveObj);
    }
    const zone = World.gameMap.getZone(FIX.x, FIX.z, FIX.level);
    World.currentTick = 100;
    if (bound === 'held') state._activePlayer.invAdd(P, G, 3);
    if (bound === 'badobj') for (const inv of [P, R]) state._activePlayer.getInventory(inv).set(0, { id: 99999, count: 2 });
    if (bound === 'badmid') {
        for (const inv of [P, R]) {
            const c = state._activePlayer.getInventory(inv);
            c.set(0, { id: G, count: 5 });
            c.set(1, { id: 99999, count: 2 });
            c.set(2, { id: D, count: 1 });
        }
    }
    if (bound === 'badobj2') state._activePlayer2.getInventory(P).set(0, { id: 99999, count: 2 });
    if (bound === 'stale') {
        // an obj lies in the zone, OBJ_FINDALLZONE has run on it, and a tick has passed
        zone.addStaticObj(new Obj(FIX.level, FIX.x, FIX.z, EntityLifeCycle.RESPAWN, G, 3));
        state.pushInt(TOKENS.C);
        handlers[ScriptOpcode.OBJ_FINDALLZONE](state);
        World.currentTick = 101;
    }
    for (const a of args === '' ? [] : args.split(',')) {
        if (!(a in TOKENS) && !/^-?\d+$/.test(a)) throw new Error('bad argument ' + a);
        state.pushInt(a in TOKENS ? TOKENS[a] : parseInt(a));
    }
    let outcome: string;
    let message = '';
    let at = '';
    try {
        handlers[opcode](state);
        outcome = 'ok';
        if (mode === 'none') {
            const left: string[] = state.intStack.slice(0, Math.max(0, state.isp)).map((v: number) => (v === G ? 'G' : String(v ?? 0)));
            for (let i = 0; i < state.ssp; i++) left.push('str');
            outcome += '[' + left.join(' ') + ']';
        }
    } catch (e: any) {
        outcome = classify(e);
        message = String(e?.message ?? e);
        at = noteThrow(e);
    }
    if (bound === 'stale') W.gameMap.zonemap.zones.clear();
    const out = [op, args, bound, outcome, message, at];
    if (bound.startsWith('bad')) {
        // what the inventories hold afterwards
        const holds = (c: any) => (c ? c.items.flatMap((o: any, slot: number) => (o ? [`${slot}=${o.id}*${o.count}`] : [])).join(' ') : '');
        const [one, two] = [state._activePlayer.invs, state._activePlayer2.invs];
        out.push([one.get(P), one.get(R), two.get(P), World.getInventory(S)].map(holds).join(';'));
    }
    for (const x of out) if (x.includes('|') || x.includes('\n')) throw new Error('separator in field: ' + x);
    return out.join('|');
}

export function objInvOps(dir: string) {
    checkFixtures();
    worldStub.addObj = () => {};
    worldStub.removeObj = () => {};
    worldStub.getObj = () => null;
    const out: string[] = [...HEADER];
    for (const t of ['P', 'R', 'S', 'G', 'D', 'M', 'A']) {
        const id = TOKENS[t];
        const name = 'PRS'.includes(t) ? InvType.get(id).debugname : t === 'A' ? ParamType.get(id).debugname : ObjType.get(id).debugname;
        out.push(`# tok ${t} ${id} ${name}`);
    }
    let count = 0;
    for (const mode of ['none', 'player', 'protected', 'both', 'pair'] as Mode[]) {
        out.push('# mode ' + mode);
        for (const c of mode === 'none' ? [...CASES, ...STALE] : mode === 'player' ? [...CASES, ...HELD] : mode === 'both' ? [...CASES, ...BADOBJ] : CASES) {
            out.push(run(mode, true, c));
            count++;
        }
        out.push('# world members false');
        for (const c of MEMBERS_FALSE) {
            out.push(run(mode, false, c));
            count++;
        }
    }
    (Environment as any).NODE_MEMBERS = true;
    delete worldStub.addObj;
    delete worldStub.removeObj;
    delete worldStub.getObj;
    fs.writeFileSync(`${dir}/ts225_objinv_vectors.txt`, out.join('\n') + '\n');
    console.log(`ts225_objinv_vectors.txt: ${count} calls, ${Object.keys(handlers).length} opcodes`);
}

const HEADER = `# What the obj / inv command handlers of Engine-TS e1dea19f do with each
# input. Every line is one call of the real handler (ObjOps.ts / InvOps.ts)
# on a real ScriptState, RUN under bun at the pin by testdata/ts225gen
# (objinv.mts), World.addObj / removeObj / getObj stubbed:
#
#   COMMAND|arguments in popInts order|bound|outcome|thrown message|thrown at
#
# bound: obj — an active_obj is bound; stale — an obj lies in the zone,
# OBJ_FINDALLZONE ran on it in the tick before; held — the player's inv P
# holds 3 of G; badobj — slot 0 of the player's invs P and R holds 2 of
# obj 99999, which no config has; badobj2 — slot 0 of the second player's P;
# badmid — the player's P and R hold 5 of G, 2 of obj 99999, 1 of D in slots 0
# to 2; - none of these. These three kinds of row have one field more: what
# the inventories hold after the call, "slot=obj*count ..." of the player's
# P;R;the second player's P;S.
#
# The sections differ in what is bound to the state:
#   mode none       no player, no protected access
#   mode player     active_player, no protected access
#   mode protected  active_player with protected access
#   mode both       active_player and active_player2, both protected
#   mode pair       active_player and active_player2, neither protected
# and, inside each, the lines after "world members false" ran with
# Environment.NODE_MEMBERS = false.
#
# Argument tokens: P an inv with protect=no, R an inv with protect=yes,
# S a shared inv (protect=yes), G a stackable obj, D a dummyitem obj,
# M a members obj, C a valid coord, A an int param, X an id with no config
# (99999), N -1, anything else the number itself. "# tok" gives the id and
# the debug name of each config. Inventories start empty.
#
# Outcome: ok — in mode none followed by [ints left on the stack, G for the
# obj id; "str" per string] — or the class of what was thrown:
#   pointer    "Required pointer: ActivePlayer, current: ..." — the
#              checkedHandler(ActivePlayer, ...) wrapper every inv command but
#              the four inv-type reads has at this pin; it runs before the
#              handler pops anything
#   player     "Attempt to access null active_player" / "player is null"
#   activeobj  "Attempt to access null active_obj"
#   protect    "... requires protected access ..."
#   dummy      "dummyitem in non-dummyinv" / "attempted to add dummy item"
#   bad:<v>    the <v> validator rejected an input
#   null       "An input number was null(-1)."
#   size       "$count is out of range"
#   slot       "... Invalid slot ..." (also from / to slot)
#   empty      "$slot is empty" / "Invalid from obj was null ..."
#   noinv      "invTotalParam: Invalid inventory type"
#   invnull    "inv is null"
#   olditer    "[ObjIterator] tried to use an old iterator. ..."
#   typeerror  a TypeError of the JavaScript engine; other: anything else
# The thrown message is err.message as thrown (ScriptRunner.execute puts the
# opcode in front of it); the Go handler must return exactly that text.
# "thrown at" is the line of the reference that threw.`.split('\n');

// the obj iterator of an earlier tick (ScriptIterators.ts:399-405)
const STALE = ['OBJ_FINDNEXT||stale'];

// with an obj in the inventory: only then is the param looked at (Player.ts:1677-1684)
const HELD = ['INV_TOTALPARAM|P,X|held', 'INV_TOTALPARAM|P,N|held', 'INV_TOTALPARAM|P,A|held', 'INV_TOTALPARAM_STACK|P,X|held', 'INV_TOTALPARAM_STACK|P,A|held'];

// with an obj the pack does not have in slot 0 — a save older than the pack: ObjType.get
// gives undefined for it
const BADOBJ = ['INV_DROPSLOT|P,C,0,100|badobj', 'INV_DROPALL|P,C,100|badobj', 'INV_GETOBJ|P,0|badobj', 'INV_GETNUM|P,0|badobj', 'INV_MOVEFROMSLOT|P,S,0|badobj', 'INV_MOVETOSLOT|P,S,0,0|badobj', 'INV_DELSLOT|P,0|badobj', 'INV_CLEAR|P|badobj', 'INV_TOTALCAT|P,0|badobj', 'INV_TOTALPARAM|P,A|badobj', 'INV_TOTALPARAM|P,X|badobj', 'BOTH_MOVEINV|P,S|badobj', 'BOTH_DROPSLOT|P,C,0,100|badobj', 'INV_CHANGESLOT|P,G,G,1|badobj', 'INV_FREESPACE|P|badobj', 'INV_DROPSLOT|R,C,0,100|badobj', 'INV_DROPALL|R,C,100|badobj', 'INV_MOVEFROMSLOT|R,P,0|badobj', 'BOTH_MOVEINV|R,S|badobj', 'BOTH_DROPSLOT|R,C,0,100|badobj', 'BOTH_MOVEINV|P,S|badobj2', 'INV_DROPSLOT|P,C,1,100|badmid', 'INV_DROPALL|P,C,100|badmid', 'INV_DROPALL|R,C,100|badmid', 'INV_MOVEFROMSLOT|P,R,1|badmid', 'BOTH_MOVEINV|P,P|badmid', 'BOTH_MOVEINV|R,P|badmid', 'BOTH_DROPSLOT|P,C,1,100|badmid'];

const MEMBERS_FALSE = ['OBJ_ADD|C,M,1,100|-', 'OBJ_ADDALL|C,M,1,100|-'];

// COMMAND|arguments|obj or -
const CASES = `
INV_ALLSTOCK|P|-
INV_ALLSTOCK|R|-
INV_ALLSTOCK|S|-
INV_ALLSTOCK|X|-
INV_ALLSTOCK|N|-
INV_SIZE|P|-
INV_SIZE|R|-
INV_SIZE|S|-
INV_SIZE|X|-
INV_SIZE|N|-
INV_DEBUGNAME|P|-
INV_DEBUGNAME|R|-
INV_DEBUGNAME|S|-
INV_DEBUGNAME|X|-
INV_DEBUGNAME|N|-
INV_STOCKBASE|P,G|-
INV_STOCKBASE|R,G|-
INV_STOCKBASE|S,G|-
INV_STOCKBASE|X,G|-
INV_STOCKBASE|N,G|-
INV_STOCKBASE|P,D|-
INV_STOCKBASE|P,X|-
INV_STOCKBASE|P,N|-
INV_STOCKBASE|R,X|-
INV_ADD|P,G,1|-
INV_ADD|R,G,1|-
INV_ADD|S,G,1|-
INV_ADD|X,G,1|-
INV_ADD|N,G,1|-
INV_ADD|P,D,1|-
INV_ADD|P,X,1|-
INV_ADD|P,N,1|-
INV_ADD|P,G,0|-
INV_ADD|P,G,N|-
INV_ADD|R,X,1|-
INV_ADD|R,D,1|-
INV_ADD|P,D,0|-
INV_CHANGESLOT|P,G,G,1|-
INV_CHANGESLOT|R,G,G,1|-
INV_CHANGESLOT|S,G,G,1|-
INV_CHANGESLOT|X,G,G,1|-
INV_CHANGESLOT|N,G,G,1|-
INV_CHANGESLOT|P,D,G,1|-
INV_CHANGESLOT|P,X,G,1|-
INV_CHANGESLOT|P,N,G,1|-
INV_CHANGESLOT|P,G,D,1|-
INV_CHANGESLOT|P,G,X,1|-
INV_CHANGESLOT|P,G,N,1|-
INV_CHANGESLOT|P,G,G,0|-
INV_CHANGESLOT|P,G,G,N|-
INV_CHANGESLOT|R,X,G,1|-
INV_CHANGESLOT|R,G,X,1|-
INV_CLEAR|P|-
INV_CLEAR|R|-
INV_CLEAR|S|-
INV_CLEAR|X|-
INV_CLEAR|N|-
INV_DEL|P,G,1|-
INV_DEL|R,G,1|-
INV_DEL|S,G,1|-
INV_DEL|X,G,1|-
INV_DEL|N,G,1|-
INV_DEL|P,D,1|-
INV_DEL|P,X,1|-
INV_DEL|P,N,1|-
INV_DEL|P,G,0|-
INV_DEL|P,G,N|-
INV_DEL|R,X,1|-
INV_DELSLOT|P,0|-
INV_DELSLOT|R,0|-
INV_DELSLOT|S,0|-
INV_DELSLOT|X,0|-
INV_DELSLOT|N,0|-
INV_DELSLOT|P,N|-
INV_DROPITEM|P,C,G,1,100|-
INV_DROPITEM|R,C,G,1,100|-
INV_DROPITEM|S,C,G,1,100|-
INV_DROPITEM|X,C,G,1,100|-
INV_DROPITEM|N,C,G,1,100|-
INV_DROPITEM|P,N,G,1,100|-
INV_DROPITEM|P,C,D,1,100|-
INV_DROPITEM|P,C,X,1,100|-
INV_DROPITEM|P,C,N,1,100|-
INV_DROPITEM|P,C,G,0,100|-
INV_DROPITEM|P,C,G,N,100|-
INV_DROPITEM|P,C,G,1,0|-
INV_DROPITEM|P,C,G,1,N|-
INV_DROPITEM|R,C,X,1,100|-
INV_DROPITEM_DELAYED|P,C,G,1,100,5|-
INV_DROPITEM_DELAYED|R,C,G,1,100,5|-
INV_DROPITEM_DELAYED|S,C,G,1,100,5|-
INV_DROPITEM_DELAYED|X,C,G,1,100,5|-
INV_DROPITEM_DELAYED|N,C,G,1,100,5|-
INV_DROPITEM_DELAYED|P,N,G,1,100,5|-
INV_DROPITEM_DELAYED|P,C,D,1,100,5|-
INV_DROPITEM_DELAYED|P,C,X,1,100,5|-
INV_DROPITEM_DELAYED|P,C,N,1,100,5|-
INV_DROPITEM_DELAYED|P,C,G,0,100,5|-
INV_DROPITEM_DELAYED|P,C,G,N,100,5|-
INV_DROPITEM_DELAYED|P,C,G,1,0,5|-
INV_DROPITEM_DELAYED|P,C,G,1,N,5|-
INV_DROPITEM_DELAYED|P,C,G,1,100,0|-
INV_DROPITEM_DELAYED|P,C,G,1,100,N|-
INV_DROPITEM_DELAYED|R,C,X,1,100,5|-
INV_DROPSLOT|P,C,0,100|-
INV_DROPSLOT|R,C,0,100|-
INV_DROPSLOT|S,C,0,100|-
INV_DROPSLOT|X,C,0,100|-
INV_DROPSLOT|N,C,0,100|-
INV_DROPSLOT|P,N,0,100|-
INV_DROPSLOT|P,C,N,100|-
INV_DROPSLOT|P,C,0,0|-
INV_DROPSLOT|P,C,0,N|-
INV_FREESPACE|P|-
INV_FREESPACE|R|-
INV_FREESPACE|S|-
INV_FREESPACE|X|-
INV_FREESPACE|N|-
INV_GETNUM|P,0|-
INV_GETNUM|R,0|-
INV_GETNUM|S,0|-
INV_GETNUM|X,0|-
INV_GETNUM|N,0|-
INV_GETNUM|P,N|-
INV_GETOBJ|P,0|-
INV_GETOBJ|R,0|-
INV_GETOBJ|S,0|-
INV_GETOBJ|X,0|-
INV_GETOBJ|N,0|-
INV_GETOBJ|P,N|-
INV_ITEMSPACE|P,G,1,1|-
INV_ITEMSPACE|R,G,1,1|-
INV_ITEMSPACE|S,G,1,1|-
INV_ITEMSPACE|X,G,1,1|-
INV_ITEMSPACE|N,G,1,1|-
INV_ITEMSPACE|P,D,1,1|-
INV_ITEMSPACE|P,X,1,1|-
INV_ITEMSPACE|P,N,1,1|-
INV_ITEMSPACE|P,G,0,1|-
INV_ITEMSPACE|P,G,N,1|-
INV_ITEMSPACE|P,G,1,0|-
INV_ITEMSPACE|P,G,1,N|-
INV_ITEMSPACE|R,X,1,1|-
INV_ITEMSPACE|X,X,0,1|-
INV_ITEMSPACE|P,G,1,9999|-
INV_ITEMSPACE2|P,G,1,1|-
INV_ITEMSPACE2|R,G,1,1|-
INV_ITEMSPACE2|S,G,1,1|-
INV_ITEMSPACE2|X,G,1,1|-
INV_ITEMSPACE2|N,G,1,1|-
INV_ITEMSPACE2|P,D,1,1|-
INV_ITEMSPACE2|P,X,1,1|-
INV_ITEMSPACE2|P,N,1,1|-
INV_ITEMSPACE2|P,G,0,1|-
INV_ITEMSPACE2|P,G,N,1|-
INV_ITEMSPACE2|P,G,1,0|-
INV_ITEMSPACE2|P,G,1,N|-
INV_ITEMSPACE2|R,X,1,1|-
INV_ITEMSPACE2|X,X,0,1|-
INV_MOVEFROMSLOT|P,P,0|-
INV_MOVEFROMSLOT|R,P,0|-
INV_MOVEFROMSLOT|S,P,0|-
INV_MOVEFROMSLOT|X,P,0|-
INV_MOVEFROMSLOT|N,P,0|-
INV_MOVEFROMSLOT|P,R,0|-
INV_MOVEFROMSLOT|P,S,0|-
INV_MOVEFROMSLOT|P,X,0|-
INV_MOVEFROMSLOT|P,N,0|-
INV_MOVEFROMSLOT|P,P,N|-
INV_MOVEFROMSLOT|S,R,0|-
INV_MOVETOSLOT|P,P,0,0|-
INV_MOVETOSLOT|R,P,0,0|-
INV_MOVETOSLOT|S,P,0,0|-
INV_MOVETOSLOT|X,P,0,0|-
INV_MOVETOSLOT|N,P,0,0|-
INV_MOVETOSLOT|P,R,0,0|-
INV_MOVETOSLOT|P,S,0,0|-
INV_MOVETOSLOT|P,X,0,0|-
INV_MOVETOSLOT|P,N,0,0|-
INV_MOVETOSLOT|P,P,N,0|-
INV_MOVETOSLOT|P,P,0,N|-
INV_MOVETOSLOT|S,R,0,0|-
BOTH_MOVEINV|P,P|-
BOTH_MOVEINV|R,P|-
BOTH_MOVEINV|S,P|-
BOTH_MOVEINV|X,P|-
BOTH_MOVEINV|N,P|-
BOTH_MOVEINV|P,R|-
BOTH_MOVEINV|P,S|-
BOTH_MOVEINV|P,X|-
BOTH_MOVEINV|P,N|-
INV_MOVEITEM|P,P,G,1|-
INV_MOVEITEM|R,P,G,1|-
INV_MOVEITEM|S,P,G,1|-
INV_MOVEITEM|X,P,G,1|-
INV_MOVEITEM|N,P,G,1|-
INV_MOVEITEM|P,R,G,1|-
INV_MOVEITEM|P,S,G,1|-
INV_MOVEITEM|P,X,G,1|-
INV_MOVEITEM|P,N,G,1|-
INV_MOVEITEM|P,P,D,1|-
INV_MOVEITEM|P,P,X,1|-
INV_MOVEITEM|P,P,N,1|-
INV_MOVEITEM|P,P,G,0|-
INV_MOVEITEM|P,P,G,N|-
INV_MOVEITEM|R,R,X,1|-
INV_MOVEITEM|S,R,G,1|-
INV_MOVEITEM_CERT|P,P,G,1|-
INV_MOVEITEM_CERT|R,P,G,1|-
INV_MOVEITEM_CERT|S,P,G,1|-
INV_MOVEITEM_CERT|X,P,G,1|-
INV_MOVEITEM_CERT|N,P,G,1|-
INV_MOVEITEM_CERT|P,R,G,1|-
INV_MOVEITEM_CERT|P,S,G,1|-
INV_MOVEITEM_CERT|P,X,G,1|-
INV_MOVEITEM_CERT|P,N,G,1|-
INV_MOVEITEM_CERT|P,P,D,1|-
INV_MOVEITEM_CERT|P,P,X,1|-
INV_MOVEITEM_CERT|P,P,N,1|-
INV_MOVEITEM_CERT|P,P,G,0|-
INV_MOVEITEM_CERT|P,P,G,N|-
INV_MOVEITEM_CERT|R,R,X,1|-
INV_MOVEITEM_UNCERT|P,P,G,1|-
INV_MOVEITEM_UNCERT|R,P,G,1|-
INV_MOVEITEM_UNCERT|S,P,G,1|-
INV_MOVEITEM_UNCERT|X,P,G,1|-
INV_MOVEITEM_UNCERT|N,P,G,1|-
INV_MOVEITEM_UNCERT|P,R,G,1|-
INV_MOVEITEM_UNCERT|P,S,G,1|-
INV_MOVEITEM_UNCERT|P,X,G,1|-
INV_MOVEITEM_UNCERT|P,N,G,1|-
INV_MOVEITEM_UNCERT|P,P,D,1|-
INV_MOVEITEM_UNCERT|P,P,X,1|-
INV_MOVEITEM_UNCERT|P,P,N,1|-
INV_MOVEITEM_UNCERT|P,P,G,0|-
INV_MOVEITEM_UNCERT|P,P,G,N|-
INV_MOVEITEM_UNCERT|R,R,X,1|-
INV_SETSLOT|P,0,G,1|-
INV_SETSLOT|R,0,G,1|-
INV_SETSLOT|S,0,G,1|-
INV_SETSLOT|X,0,G,1|-
INV_SETSLOT|N,0,G,1|-
INV_SETSLOT|P,N,G,1|-
INV_SETSLOT|P,0,D,1|-
INV_SETSLOT|P,0,X,1|-
INV_SETSLOT|P,0,N,1|-
INV_SETSLOT|P,0,G,0|-
INV_SETSLOT|P,0,G,N|-
INV_SETSLOT|R,0,X,1|-
INV_SETSLOT|R,0,D,1|-
INV_TOTAL|P,G|-
INV_TOTAL|R,G|-
INV_TOTAL|S,G|-
INV_TOTAL|X,G|-
INV_TOTAL|N,G|-
INV_TOTAL|P,D|-
INV_TOTAL|P,X|-
INV_TOTAL|P,N|-
INV_TOTAL|R,X|-
INV_TOTAL|X,N|-
INV_TOTALCAT|P,0|-
INV_TOTALCAT|R,0|-
INV_TOTALCAT|S,0|-
INV_TOTALCAT|X,0|-
INV_TOTALCAT|N,0|-
INV_TOTALCAT|P,N|-
INV_TOTALCAT|P,99999|-
INV_TRANSMIT|P,100|-
INV_TRANSMIT|R,100|-
INV_TRANSMIT|S,100|-
INV_TRANSMIT|X,100|-
INV_TRANSMIT|N,100|-
INV_TRANSMIT|P,0|-
INV_TRANSMIT|P,N|-
INVOTHER_TRANSMIT|7,P,100|-
INVOTHER_TRANSMIT|0,P,100|-
INVOTHER_TRANSMIT|N,P,100|-
INVOTHER_TRANSMIT|7,R,100|-
INVOTHER_TRANSMIT|7,S,100|-
INVOTHER_TRANSMIT|7,X,100|-
INVOTHER_TRANSMIT|7,N,100|-
INVOTHER_TRANSMIT|7,P,0|-
INVOTHER_TRANSMIT|7,P,N|-
INV_STOPTRANSMIT|100|-
INV_STOPTRANSMIT|0|-
INV_STOPTRANSMIT|N|-
BOTH_DROPSLOT|P,C,0,100|-
BOTH_DROPSLOT|R,C,0,100|-
BOTH_DROPSLOT|S,C,0,100|-
BOTH_DROPSLOT|X,C,0,100|-
BOTH_DROPSLOT|N,C,0,100|-
BOTH_DROPSLOT|P,N,0,100|-
BOTH_DROPSLOT|P,C,N,100|-
BOTH_DROPSLOT|P,C,0,0|-
BOTH_DROPSLOT|P,C,0,N|-
INV_DROPALL|P,C,100|-
INV_DROPALL|R,C,100|-
INV_DROPALL|S,C,100|-
INV_DROPALL|X,C,100|-
INV_DROPALL|N,C,100|-
INV_DROPALL|P,N,100|-
INV_DROPALL|P,C,0|-
INV_DROPALL|P,C,N|-
INV_TOTALPARAM|P,A|-
INV_TOTALPARAM|R,A|-
INV_TOTALPARAM|S,A|-
INV_TOTALPARAM|X,A|-
INV_TOTALPARAM|N,A|-
INV_TOTALPARAM|P,X|-
INV_TOTALPARAM_STACK|P,A|-
INV_TOTALPARAM_STACK|R,A|-
INV_TOTALPARAM_STACK|S,A|-
INV_TOTALPARAM_STACK|X,A|-
INV_TOTALPARAM_STACK|N,A|-
INV_TOTALPARAM_STACK|P,X|-
OBJ_ADD|C,G,1,100|-
OBJ_ADD|C,G,1,100|obj
OBJ_ADD|C,N,1,100|-
OBJ_ADD|C,N,1,100|obj
OBJ_ADD|C,G,N,100|-
OBJ_ADD|C,G,N,100|obj
OBJ_ADD|N,N,N,N|-
OBJ_ADD|N,N,N,N|obj
OBJ_ADD|C,X,1,100|-
OBJ_ADD|C,X,1,100|obj
OBJ_ADD|C,G,0,100|-
OBJ_ADD|C,G,0,100|obj
OBJ_ADD|N,G,1,100|-
OBJ_ADD|N,G,1,100|obj
OBJ_ADD|C,D,1,100|-
OBJ_ADD|C,D,1,100|obj
OBJ_ADD|C,G,1,N|-
OBJ_ADD|C,G,1,N|obj
OBJ_ADD|C,D,N,100|-
OBJ_ADD|C,D,N,100|obj
OBJ_ADD|C,X,N,100|-
OBJ_ADD|C,X,N,100|obj
OBJ_ADDALL|C,G,1,100|-
OBJ_ADDALL|C,G,1,100|obj
OBJ_ADDALL|C,N,1,100|-
OBJ_ADDALL|C,N,1,100|obj
OBJ_ADDALL|C,G,N,100|-
OBJ_ADDALL|C,G,N,100|obj
OBJ_ADDALL|N,N,N,N|-
OBJ_ADDALL|N,N,N,N|obj
OBJ_ADDALL|C,X,1,100|-
OBJ_ADDALL|C,X,1,100|obj
OBJ_ADDALL|C,G,0,100|-
OBJ_ADDALL|C,G,0,100|obj
OBJ_ADDALL|N,G,1,100|-
OBJ_ADDALL|N,G,1,100|obj
OBJ_ADDALL|C,D,1,100|-
OBJ_ADDALL|C,D,1,100|obj
OBJ_ADDALL|C,G,1,N|-
OBJ_ADDALL|C,G,1,N|obj
OBJ_ADDALL|C,D,N,100|-
OBJ_ADDALL|C,D,N,100|obj
OBJ_ADDALL|C,X,N,100|-
OBJ_ADDALL|C,X,N,100|obj
OBJ_PARAM|A|-
OBJ_PARAM|A|obj
OBJ_PARAM|X|-
OBJ_PARAM|X|obj
OBJ_NAME||-
OBJ_NAME||obj
OBJ_DEL||-
OBJ_DEL||obj
OBJ_COUNT||-
OBJ_COUNT||obj
OBJ_TYPE||-
OBJ_TYPE||obj
OBJ_COORD||-
OBJ_COORD||obj
OBJ_TAKEITEM|P|-
OBJ_TAKEITEM|P|obj
OBJ_TAKEITEM|R|-
OBJ_TAKEITEM|R|obj
OBJ_TAKEITEM|X|-
OBJ_TAKEITEM|X|obj
OBJ_FIND|C,G|-
OBJ_FIND|C,G|obj
OBJ_FIND|C,X|-
OBJ_FIND|C,X|obj
OBJ_FIND|N,G|-
OBJ_FIND|N,G|obj
OBJ_FIND|N,X|-
OBJ_FIND|N,X|obj
OBJ_FINDALLZONE|C|-
OBJ_FINDALLZONE|C|obj
OBJ_FINDALLZONE|N|-
OBJ_FINDALLZONE|N|obj
OBJ_FINDNEXT||-
OBJ_FINDNEXT||obj
`
    .trim()
    .split('\n');
