// Reference-vector generator for goscape's pkg/script handler tests.
//
// Calls the real command handlers of Engine-TS (rev-225 pin, e1dea19f) on a
// real ScriptState, one call per line, and records what each call did: the
// operand stacks afterwards, what was thrown, what the handler asked of the
// entities / the world, and how the script state changed.
//
// To run: copy this directory into an Engine-TS checkout at the pin as
// `gen/` (the `#/` imports resolve against that tree's package.json), then
//
//     bun run gen/all.mts <output directory>
//
// The checkout needs its packed content (`data/pack`), which World.reload()
// reads. The output files are pkg/script/testdata/ts225_*_vectors.txt.
import fs from 'fs';

import World from '#/engine/World.js';
import { ScriptOpcode } from '#/engine/script/ScriptOpcode.js';
import ScriptState from '#/engine/script/ScriptState.js';
import ScriptFile from '#/engine/script/ScriptFile.js';
import ScriptPointer from '#/engine/script/ScriptPointer.js';
import ScriptProvider from '#/engine/script/ScriptProvider.js';
import Player from '#/engine/entity/Player.js';
import Npc from '#/engine/entity/Npc.js';
import Loc from '#/engine/entity/Loc.js';
import Obj from '#/engine/entity/Obj.js';
import { EntityLifeCycle } from '#/engine/entity/EntityLifeCycle.js';
import { CoordGrid } from '#/engine/CoordGrid.js';
import Environment from '#/util/Environment.js';
import FontType from '#/cache/config/FontType.js';

export const W: any = World;
export { World, ScriptOpcode, ScriptState, ScriptFile, ScriptPointer, ScriptProvider, Player, Npc, Loc, Obj, EntityLifeCycle, CoordGrid, Environment };

// ---------------------------------------------------------------------------
// recording

let depth = 0;
let log: string[] = [];
const labels = new WeakMap<object, string>();

/** method names whose call is a read, not an effect (per receiver class) */
export const IGNORE: Record<string, Set<string>> = {
    P: new Set(['getVar', 'getVarBit', 'isValid']), // players
    N: new Set(['getVar', 'isValid']), // npcs
    L: new Set(['isValid']),
    O: new Set(),
    W: new Set() // World
};

/**
 * The members of an entity a handler works on directly (player.levels[stat] = ..,
 * player.heroPoints.clear(), ...): what is done to these is logged too. Any other
 * object-valued property is handed out as it is.
 */
export const MEMBERS = new Set(['levels', 'baseLevels', 'stats', 'heroPoints', 'cameraPackets', 'resumeButtons', 'body', 'colors']);

export function label(o: object, name: string) {
    labels.set(o, name);
}

export function render(v: any, depth = 0): string {
    if (v === null || v === undefined) return 'null';
    if (depth > 3) return '...';
    switch (typeof v) {
        case 'number':
            return Number.isInteger(v) ? String(v) : JSON.stringify(v);
        case 'bigint':
            return v.toString();
        case 'boolean':
            return v ? 'true' : 'false';
        case 'string':
            return JSON.stringify(v);
        case 'function':
            return 'fn';
    }
    const l = labels.get(v);
    if (l) return l;
    if (Array.isArray(v) || ArrayBuffer.isView(v)) return '[' + Array.from(v as any, (e: any) => render(e, depth + 1)).join(',') + ']';
    if (v instanceof ScriptFile) return 'S' + v.id;
    if (v instanceof Npc) return `Npc(${v.type},${v.x},${v.z},${v.level})`;
    if (v instanceof Loc) return `Loc(${v.type},${v.x},${v.z},${v.level},${v.shape},${v.angle})`;
    if (v instanceof Obj) return `Obj(${v.type},${v.count},${v.x},${v.z},${v.level})`;
    if (v instanceof Player) return `Player(${v.uid})`;
    const name = v.constructor && v.constructor !== Object ? v.constructor.name : '';
    const fields = Object.keys(v).filter(k => typeof v[k] !== 'function').map(k => `${k}:${render(v[k], depth + 1)}`);
    return `${name}{${fields.join(',')}}`;
}

function kindOf(labelName: string): string {
    return labelName.charAt(0);
}

function wrapMember(target: any, name: string, owner: string): any {
    return new Proxy(target, {
        get(t, prop) {
            const v = Reflect.get(t, prop, t);
            if (typeof v === 'function' && typeof prop === 'string') {
                return function (...args: any[]) {
                    if (depth === 0 && !IGNORE[kindOf(owner)]?.has(`${name}.${prop}`)) {
                        log.push(`${owner} ${name}.${prop}(${args.map(a => render(a)).join(',')})`);
                    }
                    depth++;
                    try {
                        return v.apply(t, args);
                    } finally {
                        depth--;
                    }
                };
            }
            return v;
        },
        set(t, prop, value) {
            if (depth === 0) log.push(`${owner} ${name}[${String(prop)}]=${render(value)}`);
            return Reflect.set(t, prop, value, t);
        }
    });
}

/** Wraps an entity so that what a handler does to it directly is logged. */
export function wrapEntity<T extends object>(target: T, name: string): T {
    labels.set(target, name);
    const members = new Map<string, any>();
    const p: any = new Proxy(target, {
        get(t: any, prop) {
            const v = Reflect.get(t, prop, t);
            if (typeof prop !== 'string') return v;
            if (typeof v === 'function') {
                return function (...args: any[]) {
                    const logged = depth === 0 && !IGNORE[kindOf(name)]?.has(prop);
                    if (logged) log.push(`${name} ${prop}(${args.map(a => render(a)).join(',')})`);
                    const at = log.length;
                    depth++;
                    try {
                        return v.apply(t, args);
                    } catch (e) {
                        // the call threw in the entity's own code: it is the throw that is
                        // recorded, not a request that was carried out
                        if (logged) log.splice(at - 1, 1);
                        throw e;
                    } finally {
                        depth--;
                    }
                };
            }
            if (depth === 0 && v !== null && typeof v === 'object' && MEMBERS.has(prop)) {
                let m = members.get(prop);
                if (!m || m.raw !== v) {
                    m = { raw: v, proxy: wrapMember(v, prop, name) };
                    members.set(prop, m);
                }
                return m.proxy;
            }
            return v;
        },
        set(t, prop, value) {
            if (depth === 0) log.push(`${name} ${String(prop)}=${render(value)}`);
            return Reflect.set(t, prop, value, t);
        }
    });
    labels.set(p, name);
    return p;
}

/** Replaces every method of the World singleton with a logging wrapper. */
const worldOrig: Record<string, Function> = {};
export const worldStub: Record<string, Function> = {};
function wrapWorld() {
    const proto = Object.getPrototypeOf(World);
    for (const name of Object.getOwnPropertyNames(proto)) {
        const d = Object.getOwnPropertyDescriptor(proto, name)!;
        if (typeof d.value !== 'function' || name === 'constructor') continue;
        worldOrig[name] = d.value;
        W[name] = function (...args: any[]) {
            if (depth === 0 && !IGNORE.W.has(name)) {
                log.push(`W ${name}(${args.map(a => render(a)).join(',')})`);
            }
            depth++;
            try {
                return (worldStub[name] ?? worldOrig[name]).apply(World, args);
            } finally {
                depth--;
            }
        };
    }
}

// ---------------------------------------------------------------------------
// where an error was thrown

/** every throw recorded so far: "File.ts:line" -> how many calls threw there */
export const SITES = new Map<string, number>();
/** the validators that have rejected an input: their name in the message ("Loc type", "Coord", ...) */
export const VALIDATORS = new Map<string, number>();

/**
 * The place in the reference's own source an error came from: the first frame
 * of its stack under src/, as "File.ts:line". For an explicit `throw` that is
 * the throw statement; for an error the JavaScript engine raises (a TypeError
 * reading a property of undefined) it is the expression that raised it.
 */
export function siteOf(e: any): string {
    const stack: string = String(e?.stack ?? '');
    for (const line of stack.split('\n')) {
        const m = /\/src\/(?:[\w.-]+\/)*([\w.-]+\.ts):(\d+):\d+\)?$/.exec(line);
        if (m) return `${m[1]}:${m[2]}`;
    }
    return '?';
}

export function noteThrow(e: any): string {
    const at = siteOf(e);
    SITES.set(at, (SITES.get(at) ?? 0) + 1);
    const msg = String(e?.message ?? e);
    const m = /^An input for an? (\w+(?: type)?) was /.exec(msg);
    if (m) VALIDATORS.set(m[1], (VALIDATORS.get(m[1]) ?? 0) + 1);
    return at;
}

/**
 * Writes the coverage of the reference's throw sites by the vectors: every
 * `throw` statement of the script runtime and of the entity code the handlers
 * call into, with the number of recorded calls that threw there (0 = no vector
 * reaches it), then the places where the JavaScript engine raised an error of
 * its own, then every validator of ScriptValidators.ts.
 */
export function writeSites(dir: string, file: string) {
    const sources = [
        ...fs.readdirSync('src/engine/script').filter(f => f.endsWith('.ts')).map(f => 'src/engine/script/' + f),
        ...fs.readdirSync('src/engine/script/handlers').filter(f => f.endsWith('.ts')).map(f => 'src/engine/script/handlers/' + f),
        'src/engine/entity/Player.ts',
        'src/engine/Inventory.ts',
        'src/engine/entity/EntityList.ts'
    ].sort();
    const out: string[] = [
        '# Which throw sites of Engine-TS e1dea19f the handler vectors reach, written by',
        '# testdata/ts225gen (harness.mts writeSites) from the same run that wrote the',
        '# vector files. Tab-separated:',
        '#   throw      File.ts:line  calls  the throw statement',
        '#   engine     File.ts:line  calls  an error the JavaScript engine raised there',
        '#   validator  name          calls  a validator of ScriptValidators.ts, by the name in its message',
        '# "calls" is the number of recorded calls that threw there; 0 means no vector',
        '# reaches the site (pkg/script/throw_sites_test.go lists why, site by site).'
    ];
    const seen = new Set<string>();
    for (const src of sources) {
        const base = src.substring(src.lastIndexOf('/') + 1);
        const lines = fs.readFileSync(src, 'utf8').split('\n');
        lines.forEach((text, i) => {
            if (!/\bthrow\b/.test(text)) return;
            const at = `${base}:${i + 1}`;
            seen.add(at);
            out.push(['throw', at, String(SITES.get(at) ?? 0), text.trim()].join('\t'));
        });
    }
    for (const at of [...SITES.keys()].sort()) {
        if (!seen.has(at)) out.push(['engine', at, String(SITES.get(at)), ''].join('\t'));
    }
    const validators = fs.readFileSync('src/engine/script/ScriptValidators.ts', 'utf8');
    for (const m of validators.matchAll(/new ScriptInput(ConfigType|Range|Coord)Validator\((?:.*), '(\w+)'\)/g)) {
        const name = m[1] === 'ConfigType' ? m[2] + ' type' : m[2];
        out.push(['validator', name, String(VALIDATORS.get(name) ?? 0), ''].join('\t'));
    }
    fs.writeFileSync(`${dir}/${file}`, out.join('\n') + '\n');
    console.log(`${file}: ${out.filter(l => l.startsWith('throw\t')).length} throw statements, ${out.filter(l => /^throw\t\S+\t0\t/.test(l)).length} not reached`);
}

// ---------------------------------------------------------------------------
// error classification

export function kind(e: any): string {
    const msg: string = e?.message ?? String(e);
    if (e instanceof TypeError) return 'typeerror';
    if (e instanceof RangeError) return 'rangeerror';
    // REVISION-SPECIFIC (e1dea19f): most player, npc, loc and inv commands are
    // wrapped in checkedHandler(pointer, ...) (ScriptPointer.ts:47-56), whose
    // pointerCheck throws "Required pointer: <name>, current: <names>" before
    // the handler runs. It is filed under the class of the pointer that is
    // missing; a missing Protected* pointer is "protect" when the plain
    // player pointer is there and "player" when even that is not.
    const req = /^Required pointer: (\w+), current: (.*)$/.exec(msg);
    if (req) {
        const [, need, have] = req;
        if (need.startsWith('ProtectedActivePlayer')) {
            const plain = need.replace('Protected', '');
            return have.split(', ').includes(plain) ? 'protect' : 'player';
        }
        if (need.startsWith('ActivePlayer')) return 'player';
        if (need.startsWith('ActiveNpc')) return 'npc';
        if (need.startsWith('ActiveLoc')) return 'loc';
        if (need.startsWith('ActiveObj')) return 'obj';
    }
    if (/null active_player|player is null|No (primary|secondary) active_player/.test(msg)) return 'player';
    if (/null active_npc|No (primary|secondary) active_npc/.test(msg)) return 'npc';
    if (/null active_loc/.test(msg)) return 'loc';
    if (/null active_obj/.test(msg)) return 'obj';
    if (/requires protected access/.test(msg)) return 'protect';
    let m = /An input for an? (\w+) type was not valid/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    m = /An input for an? (\w+) was out of range/.exec(msg);
    if (m) return 'bad:' + m[1].toLowerCase();
    if (/input number was null/.test(msg)) return 'null';
    if (/input number was negative/.test(msg)) return 'negative';
    if (/input string was null/.test(msg)) return 'strnull';
    if (/is not safe to use in this trigger/.test(msg)) return 'trigger';
    if (/^unimplemented$/.test(msg)) return 'unimplemented';
    if (/Unable to find (queue|timer) script|unable to find proc/.test(msg)) return 'noscript';
    if (/^stack overflow$/.test(msg)) return 'overflow';
    if (/No table selected/.test(msg)) return 'notable';
    if (/Tuple index out-of-bounds/.test(msg)) return 'tuple';
    if (/Type validation error/.test(msg)) return 'enumtype';
    if (/attempted to use invalid (player|npc) uid/.test(msg)) return 'baduid';
    if (/^Invalid op(loc|npc|obj|player)/.test(msg)) return 'badop';
    if (/^Invalid npc\.$/.test(msg)) return 'badnpc';
    if (/^Invalid idk slot/.test(msg)) return 'badslot';
    if (/tried to use an old iterator/.test(msg)) return 'olditer';
    return 'other';
}

// ---------------------------------------------------------------------------
// tokens and config dumps

export const TOK: Record<string, number> = { N: -1, X: 99999 };
const header: string[] = [];
const dumped = new Set<string>();

export function tok(name: string, value: number) {
    TOK[name] = value;
}

/** Declares a config the Go side has to rebuild: `#cfg kind {json}`. */
export function cfg(kindName: string, fields: Record<string, any>) {
    const line = `#cfg ${kindName} ${JSON.stringify(fields)}`;
    if (!dumped.has(line)) {
        dumped.add(line);
        header.push(line);
    }
}

export function val(t: string | number): number {
    if (typeof t === 'number') return t;
    if (t in TOK) return TOK[t];
    if (!/^-?\d+$/.test(t)) throw new Error('unknown token ' + t);
    return parseInt(t);
}

// ---------------------------------------------------------------------------
// one call

export interface Fixture {
    state: any;
    P1?: any;
    P2?: any;
    N1?: any;
    N2?: any;
    L1?: any;
    L2?: any;
    O1?: any;
    O2?: any;
}

export interface Case {
    op: string;
    operand?: number | string;
    sop?: string; // string operand
    ints?: (string | number)[];
    strs?: string[];
    setup: string;
    prep?: string[];
    mask?: boolean; // the result depends on the clock: record only how many ints
}

export type Prep = (fx: Fixture, arg: string) => void;
export const PREPS: Record<string, Prep> = {};
export const HOOKS: { entity: ((fx: Fixture) => void)[]; after: ((fx: Fixture, out: string[]) => void)[] } = { entity: [], after: [] };

/** what the fixtures look like; the Go side builds the same */
export const FIX = {
    x: 3200,
    z: 3200,
    level: 0,
    npcType: 0,
    locType: 0,
    locShape: 10,
    locAngle: 0,
    objType: 0,
    objCount: 3
};

const PTR_NAMES = ['ActivePlayer', 'ActivePlayer2', 'ProtectedActivePlayer', 'ProtectedActivePlayer2', 'ActiveNpc', 'ActiveNpc2', 'ActiveLoc', 'ActiveLoc2', 'ActiveObj', 'ActiveObj2'];
const EXEC_NAMES: Record<number, string> = { [-1]: 'ABORTED', 0: 'RUNNING', 1: 'FINISHED', 2: 'SUSPENDED', 3: 'PAUSEBUTTON', 4: 'COUNTDIALOG', 5: 'NPC_SUSPENDED', 6: 'WORLD_SUSPENDED' };

/** the uid of fixture player n: its slot under the low 21 bits of its name hash (World.getPlayerByUid) */
export function uidOf(n: number): number {
    return ((n & 0x1fffff) << 11) | n;
}

export function mkPlayer(n: number): any {
    const p: any = new Player('p' + n, BigInt(n), BigInt(n));
    p.x = FIX.x + (n - 1);
    p.z = FIX.z;
    p.level = FIX.level;
    p.slot = n;
    p.uid = uidOf(n);
    p.isActive = true;
    p.displayName = 'P' + n;
    p.addWealthEvent = function () {};
    return p;
}

function snapshot(state: any) {
    return {
        exec: state.execution,
        pc: state.pc,
        fp: state.fp,
        ptr: PTR_NAMES.map((_, i) => state.pointerGet(i)),
        act: [state._activePlayer, state._activePlayer2, state._activeNpc, state._activeNpc2, state._activeLoc, state._activeLoc2, state._activeObj, state._activeObj2],
        // an unset local reads as 0 / '' (pushInt(undefined), popString's `?? ''`)
        il: JSON.stringify(Array.from(state.intLocals, (v: any) => v ?? 0)),
        sl: JSON.stringify(Array.from(state.stringLocals, (v: any) => v ?? '')),
        script: state.script,
        splitPages: JSON.stringify(state.splitPages),
        splitMesanim: state.splitMesanim,
        db: `${state.dbTable ? state.dbTable.id : -1}/${state.dbRow}/${JSON.stringify(state.dbRowQuery)}`,
        lastInt: state.lastInt,
        iters: [state.playerIterator, state.npcIterator, state.locIterator, state.objIterator],
        vars: Array.from(World.vars as Int32Array),
        // PUSH_VARS reads `World.varsString[id] ?? ''`: unset and empty are one
        varsString: Array.from(World.varsString, (v: any) => v ?? '')
    };
}

const ACT_KEYS = ['ap', 'ap2', 'an', 'an2', 'al', 'al2', 'ao', 'ao2'];
const ITER_KEYS = ['player', 'npc', 'loc', 'obj'];

function stateDiff(a: ReturnType<typeof snapshot>, b: ReturnType<typeof snapshot>, state: any): string[] {
    const out: string[] = [];
    if (b.exec !== a.exec) out.push(`exec=${EXEC_NAMES[b.exec]}`);
    if (b.script !== a.script) out.push(`script=S${b.script.id}`);
    if (b.pc !== a.pc) out.push(`pc=${b.pc}`);
    if (b.fp !== a.fp) out.push(`fp=${b.fp}`);
    for (let i = 0; i < PTR_NAMES.length; i++) {
        if (a.ptr[i] !== b.ptr[i]) out.push(`ptr${b.ptr[i] ? '+' : '-'}${PTR_NAMES[i]}`);
    }
    for (let i = 0; i < ACT_KEYS.length; i++) {
        if (a.act[i] !== b.act[i]) out.push(`${ACT_KEYS[i]}=${render(b.act[i])}`);
    }
    if (a.il !== b.il) out.push(`il=${b.il}`);
    if (a.sl !== b.sl) out.push(`sl=${b.sl}`);
    if (a.splitPages !== b.splitPages) out.push(`split=${b.splitPages}`);
    if (a.splitMesanim !== b.splitMesanim) out.push(`splitanim=${b.splitMesanim}`);
    if (a.db !== b.db) out.push(`db=${b.db}`);
    if (a.lastInt !== b.lastInt) out.push(`lastint=${b.lastInt}`);
    for (let i = 0; i < ITER_KEYS.length; i++) {
        if (a.iters[i] !== b.iters[i]) out.push(`iter=${ITER_KEYS[i]}`);
    }
    for (let i = 0; i < Math.max(a.vars.length, b.vars.length); i++) {
        if (a.vars[i] !== b.vars[i]) out.push(`W vars[${i}]=${b.vars[i]}`);
    }
    for (let i = 0; i < Math.max(a.varsString.length, b.varsString.length); i++) {
        if (a.varsString[i] !== b.varsString[i]) out.push(`W varsString[${i}]=${render(b.varsString[i])}`);
    }
    return out;
}

let worldReset: () => void = () => {};
export function onWorldReset(fn: () => void) {
    const prev = worldReset;
    worldReset = () => {
        prev();
        fn();
    };
}

export function mkFixture(c: Case): Fixture {
    const op = (ScriptOpcode as any)[c.op];
    if (op === undefined) throw new Error('no opcode ' + c.op);
    const script = new ScriptFile(900000);
    script.opcodes = [op];
    script.intOperands = [val(c.operand ?? 0)];
    script.stringOperands = [c.sop ?? ''];
    script.info.scriptName = '[proc,vector]';
    const state: any = new ScriptState(script);
    state.pc = 0;
    const fx: Fixture = { state };
    worldReset();
    const s = c.setup;
    if (s.includes('p')) {
        fx.P1 = wrapEntity(mkPlayer(1), 'P1');
        state._activePlayer = fx.P1;
        state.pointerAdd(ScriptPointer.ActivePlayer);
        W.players[1] = fx.P1;
    }
    if (s.includes('P')) state.pointerAdd(ScriptPointer.ProtectedActivePlayer);
    if (s.includes('q')) {
        fx.P2 = wrapEntity(mkPlayer(2), 'P2');
        state._activePlayer2 = fx.P2;
        state.pointerAdd(ScriptPointer.ActivePlayer2);
        W.players[2] = fx.P2;
    }
    if (s.includes('Q')) state.pointerAdd(ScriptPointer.ProtectedActivePlayer2);
    const mkNpc = (nid: number) => {
        const n: any = new Npc(FIX.level, FIX.x + nid, FIX.z + 1, 1, 1, EntityLifeCycle.RESPAWN, nid, FIX.npcType, 0 as any, 0 as any);
        n.isActive = true;
        return n;
    };
    if (s.includes('n')) {
        fx.N1 = wrapEntity(mkNpc(1), 'N1');
        state._activeNpc = fx.N1;
        state.pointerAdd(ScriptPointer.ActiveNpc);
    }
    if (s.includes('m')) {
        fx.N2 = wrapEntity(mkNpc(2), 'N2');
        state._activeNpc2 = fx.N2;
        state.pointerAdd(ScriptPointer.ActiveNpc2);
    }
    const mkLoc = (i: number) => {
        const l: any = new Loc(FIX.level, FIX.x + i, FIX.z + 2, 1, 1, EntityLifeCycle.RESPAWN, FIX.locType, FIX.locShape, FIX.locAngle);
        l.isActive = true;
        return l;
    };
    if (s.includes('l')) {
        fx.L1 = wrapEntity(mkLoc(1), 'L1');
        state._activeLoc = fx.L1;
        state.pointerAdd(ScriptPointer.ActiveLoc);
    }
    if (s.includes('k')) {
        fx.L2 = wrapEntity(mkLoc(2), 'L2');
        state._activeLoc2 = fx.L2;
        state.pointerAdd(ScriptPointer.ActiveLoc2);
    }
    const mkObj = (i: number) => {
        const o: any = new Obj(FIX.level, FIX.x + i, FIX.z + 3, EntityLifeCycle.DESPAWN, FIX.objType, FIX.objCount);
        o.isActive = true;
        return o;
    };
    if (s.includes('o')) {
        fx.O1 = wrapEntity(mkObj(1), 'O1');
        state._activeObj = fx.O1;
        state.pointerAdd(ScriptPointer.ActiveObj);
    }
    if (s.includes('j')) {
        fx.O2 = wrapEntity(mkObj(2), 'O2');
        state._activeObj2 = fx.O2;
        state.pointerAdd(ScriptPointer.ActiveObj2);
    }
    for (const h of HOOKS.entity) h(fx);
    for (const p of c.prep ?? []) {
        const [name, arg] = p.split('=');
        const fn = PREPS[name];
        if (!fn) throw new Error('no prep ' + name);
        fn(fx, arg ?? '');
    }
    return fx;
}

export function runCase(handlers: any, c: Case): string {
    const fx = mkFixture(c);
    const state = fx.state;
    for (const t of c.ints ?? []) state.pushInt(val(t));
    for (const t of c.strs ?? []) state.pushString(t);
    const before = snapshot(state);
    log = [];
    depth = 0;
    let outcome = 'ok';
    let raw = '';
    let at = '';
    const realLog = console.log;
    // only the CONSOLE command prints on its own account; anything else is the engine's logger
    console.log = (...a: any[]) => {
        if (c.op === 'CONSOLE') log.push('console ' + a.map(x => render(x)).join(','));
    };
    try {
        handlers[(ScriptOpcode as any)[c.op]](state);
    } catch (e: any) {
        outcome = 'throw:' + kind(e);
        raw = String(e?.message ?? e);
        at = noteThrow(e);
    } finally {
        console.log = realLog;
        depth = 0;
    }
    const effects = [...log, ...stateDiff(before, snapshot(state), state)];
    for (const h of HOOKS.after) h(fx, effects);
    const ints = state.isp < 0 ? ['underflow'] : state.intStack.slice(0, state.isp).map((v: any) => (c.mask ? '*' : String(v ?? 0)));
    const strs = state.ssp < 0 ? ['underflow'] : state.stringStack.slice(0, state.ssp).map((v: any) => (v === undefined || v === null ? null : v));
    const f = [
        c.op,
        String(c.operand ?? 0),
        c.setup === '' ? '-' : c.setup,
        [...(c.sop !== undefined ? ['sop=' + encodeURIComponent(c.sop)] : []), ...(c.prep ?? [])].join(' '),
        (c.ints ?? []).join(','),
        JSON.stringify(c.strs ?? []),
        outcome,
        ints.join(' '),
        JSON.stringify(strs),
        effects.join('; '),
        raw,
        at
    ];
    for (const x of f) if (x.includes('\t') || x.includes('\n')) throw new Error('separator in field: ' + x);
    return f.join('\t');
}

// ---------------------------------------------------------------------------
// case tables

/** per token: what to substitute in its position, one at a time */
export const ALTS: Record<string, string[]> = {};
export function alts(token: string, list: string[]) {
    ALTS[token] = list;
}
function altsFor(t: string | number): (string | number)[] {
    const k = String(t);
    if (k in ALTS) return ALTS[k];
    if (/^-?\d+$/.test(k)) return k === '0' ? ['N', 1] : k === '-1' || k === 'N' ? [0] : [0, 'N'];
    return [];
}

export interface Spec {
    operands?: (number | string)[];
    setups: string[];
    extra?: string[]; // further full argument lists
    strs?: string[];
    strAlts?: string[][]; // further full string lists
    prep?: string[][]; // each entry is one prep set to cross with
    noalts?: boolean;
    sop?: string;
    mask?: boolean;
}

export class Suite {
    lines: string[] = [];
    count = 0;
    constructor(
        readonly handlers: any,
        readonly title: string
    ) {}

    /** base argument list crossed with per-position alternatives, operands, set-ups */
    add(op: string, base: string, spec: Spec) {
        // Commands the 274 generator has cases for that do not exist at this pin.
        if (NOT_AT_THIS_PIN.has(op)) {
            if (this.handlers[(ScriptOpcode as any)[op]] !== undefined) throw new Error(op + ' has a handler at this pin: remove it from NOT_AT_THIS_PIN');
            return;
        }
        const toks = base === '' ? [] : base.split(',');
        const argLists: string[] = [];
        const seen = new Set<string>();
        const push = (a: string) => {
            if (!seen.has(a)) {
                seen.add(a);
                argLists.push(a);
            }
        };
        push(base);
        if (!spec.noalts) {
            toks.forEach((t, i) => {
                for (const a of altsFor(t)) {
                    const c = [...toks];
                    c[i] = String(a);
                    push(c.join(','));
                }
            });
        }
        (spec.extra ?? []).forEach(push);
        const strLists = [spec.strs ?? [], ...(spec.strAlts ?? [])];
        for (const operand of spec.operands ?? [0]) {
            for (const prep of spec.prep ?? [[]]) {
                for (const setup of spec.setups) {
                    for (const a of argLists) {
                        for (const strs of strLists) {
                            this.lines.push(runCase(this.handlers, { op, operand, sop: spec.sop, ints: a === '' ? [] : a.split(','), strs, setup, prep, mask: spec.mask }));
                            this.count++;
                        }
                    }
                }
            }
        }
    }

    /** opcodes of this handler table that no case has exercised */
    missing(): string[] {
        const done = new Set(this.lines.map(l => l.split('\t')[0]));
        const names: string[] = [];
        for (const k of Object.keys(this.handlers)) {
            const name = (ScriptOpcode as any)[Number(k)];
            if (!done.has(name)) names.push(name);
        }
        return names;
    }

    write(dir: string, file: string, doc: string[]) {
        const miss = this.missing();
        if (miss.length) throw new Error(`${this.title}: no cases for ${miss.join(', ')}`);
        const out = [
            ...doc.map(d => '# ' + d),
            ...Object.keys(TOK)
                .sort()
                .filter(k => usedTokens(this.lines).has(k))
                .map(k => `#tok ${k} ${TOK[k]}`),
            ...header,
            ...this.lines
        ];
        fs.writeFileSync(`${dir}/${file}`, out.join('\n') + '\n');
        console.log(`${file}: ${this.count} calls, ${Object.keys(this.handlers).length} opcodes`);
    }
}

function usedTokens(lines: string[]): Set<string> {
    const used = new Set<string>();
    for (const l of lines) {
        const f = l.split('\t');
        // the operand, the ints, and the argument of a prep (npctype=NPCNONAME)
        for (const t of [f[1], ...f[4].split(','), ...f[3].split(' ').map(p => p.split('=')[1] ?? '')]) if (t in TOK) used.add(t);
    }
    return used;
}

export function resetHeader() {
    header.length = 0;
    dumped.clear();
}

/**
 * Commands the rev-274 / rev-254 generators have cases for that have no handler at
 * rev-225 (e1dea19f). PUSH_VARBIT and POP_VARBIT are still in the ScriptOpcode enum
 * here, but CoreOps has no handler for them.
 */
export const NOT_AT_THIS_PIN = new Set([
    'DATE_MINUTES', 'DATE_RUNEDAY', 'NPC_DESTINATION', 'MINIMAP_TOGGLE', 'P_TEMPRUN', 'P_TRANSMOGRIFY', 'SETIDKCOLOUR', 'SET_SKILL_LEVEL', 'MAP_LOC',
    'PUSH_VARBIT', 'POP_VARBIT', 'MIDI_LENGTH', 'IF_OPENOVERLAY', 'IF_SETSCROLLPOS', 'IF_ADDRESUMEBUTTON', 'SET_PLAYER_OP'
]);

export const DOC = [
    'One line per call of a real command handler of Engine-TS e1dea19f (the',
    'rev-225 pin), RUN under bun on a real ScriptState. Tab-separated:',
    '',
    '  COMMAND  operand  set-up  prep  ints pushed  strings pushed (JSON)',
    '  outcome  ints left  strings left (JSON)  effects  thrown message',
    '  thrown at',
    '',
    'operand   the instruction\'s int operand (1 = the `.`-prefixed command)',
    'set-up    what is bound to the script state, one letter each:',
    '            p active_player       P ... with protected access',
    '            q active_player2      Q ... with protected access',
    '            n active_npc          m active_npc2',
    '            l active_loc          k active_loc2',
    '            o active_obj          j active_obj2',
    '          "-" binds nothing.',
    'prep      named preparations of the fixture (see the Go test);',
    '          sop=<text> is the instruction\'s string operand, URI-encoded',
    'ints      in push order; a token stands for the number given by its',
    '          "#tok" line (N is -1, X an id no config has)',
    'outcome   ok, or throw:<class of the thrown error>. The message itself',
    '          (err.message, before ScriptRunner.execute puts the opcode in',
    '          front of it) is the field "thrown message"; the Go handler must',
    '          return an error with exactly that text. "thrown at" is the',
    '          line of the reference that threw it — the throw statement, or',
    '          for an error the JavaScript engine raised (throw:typeerror) the',
    '          expression that did; its text is bun\'s (JavaScriptCore\'s).',
    'effects   what the handler did, in order, "; "-separated: calls it made',
    '          on a bound entity (P1 P2 N1 N2 L1 L2 O1 O2) or on World (W),',
    '          fields it assigned, then how the script state changed (exec,',
    '          pc, ptr+/-, ap/ap2/an/an2/al/al2/ao/ao2 = the entity now bound,',
    '          il/sl locals, ...). Calls made inside those calls are not listed.',
    '',
    '"#cfg kind {...}" lines give the config entries the inputs refer to, as',
    'the reference has them; the Go test builds its fixtures from them.'
];

export function init() {
    World.reload();
    // every call starts from an empty world at tick 100 on a members, non-production node
    onWorldReset(() => {
        W.players.fill(undefined);
        for (const p of [...W.playerLoop.all()]) p.unlink();
        W.npcs.reset();
        W.gameMap.zonemap.zones.clear();
        W.gameMap.zonemap.grids.clear();
        World.currentTick = 100;
        (Environment as any).NODE_MEMBERS = true;
        (Environment as any).NODE_PRODUCTION = false;
    });
    FontType.load('data/pack');
    wrapWorld();
}
