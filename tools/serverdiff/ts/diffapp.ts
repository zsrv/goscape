// Entry point for the Engine-TS side of tools/serverdiff. setup.sh copies it
// into the private work directory, next to symlinks into the reference tree.
//
// It boots the UNMODIFIED reference engine (src/ is a symlink to the pinned
// tree) but:
//   - replaces Math.random with a seeded mulberry32 stream BEFORE any engine
//     module is loaded, and routes JavaRandom.nextDouble through the same
//     stream, so every random draw the engine makes comes from one sequence
//     that the goscape side reproduces number for number;
//   - hands the path finder wasm (@2004scape/rsmod-pathfinder) the key
//     material of its own generator, which is the one random choice the
//     engine does not take from Math.random (see "wasm thread_rng" below);
//   - starts the world with startCycle=false and runs World.cycle() only when
//     the control connection says "tick", swallowing the setTimeout that
//     cycle() uses to re-arm itself.
//
// Control protocol (one text line per command, on DIFF_CTRL_PORT):
//   tick        -> "ok <tick just run> <total random draws so far> <total steps off a target's tile so far>"
//   draws       -> "ok <total random draws so far>"
//   quit        -> process exits
//
// At this pin (e1dea19f, revision 225) the engine runs under bun: `bun run
// diffapp.ts`. Settings come from the .env setup.sh writes next to this file.
import fs from 'fs';
import { createRequire } from 'module';
import net from 'net';

const seed = parseInt(process.env.DIFF_SEED ?? '12345', 10) >>> 0;
const ctrlPort = parseInt(process.env.DIFF_CTRL_PORT ?? '43700', 10);
const protOut = process.env.DIFF_PROT_OUT ?? '';

let state = seed | 0;
let draws = 0;
// DIFF_TRACE=<file>: append "<draw index> <call site>" for every draw (slow).
const traceFile = process.env.DIFF_TRACE ?? '';
const traceMax = parseInt(process.env.DIFF_TRACE_MAX ?? '200000', 10);
let traceBuf: string[] = [];
let curScript = '';
function traceDraw() {
    const lines = (new Error().stack ?? '').split('\n');
    // 0 Error, 1 traceDraw, 2 mulberry32, 3 caller (or the JavaRandom shim, then its caller)
    let site = (lines[3] ?? '').trim();
    if (site.includes('diffapp.ts')) {
        site = (lines[4] ?? '').trim();
    }
    if (curScript) {
        site += ' {' + curScript + '}';
    }
    site = site.replace(/^at /, '').replace(/\(.*\/src\//, '(').replace(/:\d+\)$/, ')');
    traceBuf.push(`${draws} ${site}`);
}
function flushTrace() {
    if (traceFile && traceBuf.length) {
        fs.appendFileSync(traceFile, traceBuf.join('\n') + '\n');
        traceBuf = [];
    }
}
function mulberry32(): number {
    if (traceFile && draws < traceMax) {
        traceDraw();
    }
    draws++;
    state = (state + 0x6d2b79f5) | 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
}
Math.random = mulberry32;

// wasm thread_rng. The direction an entity standing ON its target steps off in
// (findNaivePath, PathingEntity.ts:465, Npc.ts:330, Player.ts:1049) is drawn
// inside the rsmod-pathfinder wasm by Rust's thread_rng: ChaCha12 keyed with
// 32 bytes the wasm asks globalThis.crypto.getRandomValues for (once, lazily,
// and again after every 16 384 words). Those bytes are the only way in: give
// the wasm known ones and its choices are reproducible, and goscape's side of
// the harness (pkg/util/random.ThreadRngCardinal) makes the same ones from
// the same bytes. They come from a second mulberry32 stream, seeded
// DIFF_SEED ^ 0x9e3779b9, one byte per number (its top eight bits) — not from
// the Math.random stream, whose draw count per tick must stay the engine's.
// Only requests made from the wasm's glue are answered this way.
let keyState = (seed ^ 0x9e3779b9) | 0;
let keysGiven = 0;
function keyByte(): number {
    keyState = (keyState + 0x6d2b79f5) | 0;
    let t = Math.imul(keyState ^ (keyState >>> 15), 1 | keyState);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return (t ^ (t >>> 14)) >>> 24;
}
const realGetRandomValues = globalThis.crypto.getRandomValues.bind(globalThis.crypto);
(globalThis.crypto as any).getRandomValues = (buf: any) => {
    if (!(new Error().stack ?? '').includes('rsmod-pathfinder')) {
        return realGetRandomValues(buf);
    }
    const bytes = new Uint8Array(buf.buffer, buf.byteOffset, buf.byteLength);
    for (let i = 0; i < bytes.length; i++) {
        bytes[i] = keyByte();
    }
    keysGiven++;
    console.log(`DIFF wasm thread_rng key ${keysGiven}: ${bytes.length} bytes`);
    return buf;
};

// The number of those choices is counted too — every findNaivePath call whose
// two rectangles overlap makes exactly one — by wrapping the wasm's export
// (the engine calls it through the module namespace, GameMap.ts:391), so that
// a tick in which only one server made the choice shows in the transcript
// even if the step itself ended on the same tile.
let steps = 0;
{
    const rsmod = createRequire(import.meta.url)('@2004scape/rsmod-pathfinder');
    const realFindNaivePath = rsmod.findNaivePath;
    rsmod.findNaivePath = (level: number, srcX: number, srcZ: number, destX: number, destZ: number, srcWidth: number, srcHeight: number, destWidth: number, destHeight: number, ...rest: any[]) => {
        if (!(destX >= srcX + srcWidth || destX + destWidth <= srcX || destZ >= srcZ + srcHeight || destZ + destHeight <= srcZ)) {
            steps++;
        }
        return realFindNaivePath(level, srcX, srcZ, destX, destZ, srcWidth, srcHeight, destWidth, destHeight, ...rest);
    };
}

// GameMap.init lists data/pack/server/maps/ with fs.readdirSync and loads the
// mapsquares — and with them the static npcs, whose nids follow — in whatever
// order the file system returns (GameMap.ts:63-64). goscape loads them in
// file-name order. The reference has no order of its own to match, so the
// harness gives it goscape's: without this the two servers number their npcs
// differently and nothing about npcs can be compared.
const realReaddirSync = fs.readdirSync;
(fs as any).readdirSync = (path: any, ...rest: any[]) => {
    const out = (realReaddirSync as any)(path, ...rest);
    if (typeof path === 'string' && path.replace(/\/+$/, '').endsWith('data/pack/server/maps') && Array.isArray(out)) {
        // byte order of the names, as Go's filepath.Glob returns them
        return [...out].sort((a: any, b: any) => (String(a) < String(b) ? -1 : String(a) > String(b) ? 1 : 0));
    }
    return out;
};

const { default: JavaRandom } = await import('#/util/JavaRandom.js');
(JavaRandom as any).nextDouble = () => Math.random();

const { default: World } = await import('#/engine/World.js');
const { default: TcpServer } = await import('#/server/tcp/TcpServer.js');
const { default: Environment } = await import('#/util/Environment.js');

if (traceFile) {
    // name the script a draw was made for
    const { default: ScriptRunner } = await import('#/engine/script/ScriptRunner.js');
    const realExecute = ScriptRunner.execute;
    (ScriptRunner as any).execute = function (state: any, ...rest: any[]) {
        const prev = curScript;
        curScript = state?.script?.name ?? state?.script?.info?.scriptName ?? '?';
        try {
            return (realExecute as any).call(ScriptRunner, state, ...rest);
        } finally {
            curScript = prev;
        }
    };
}


// the draws made while loading (JavaRandom's constructor seed) are not part of
// the game; restart the stream so both servers begin the run at draw 0.
if (Environment.EASY_STARTUP) {
    // app.ts:30-34 — the login, friend and logger servers as (bun) workers.
    new Worker('./src/login.ts');
    new Worker('./src/friend.ts');
    new Worker('./src/logger.ts');
}

// The dev thread (World.createDevThread -> cache/DevThread.ts, started by
// World.start whenever NODE_PRODUCTION is off) is not started. It only serves
// live content reload, and it is the one part of the engine that WRITES
// outside its run directory: loading tools/pack/PackFile.ts saves the
// server-only pack indexes into <content>/pack, and a change it notices
// repacks into data/pack — which here is a symlink into the reference tree.
// It also keeps a file watcher alive that stops bun from exiting.
(World as any).createDevThread = () => {};

await World.start(false, false);
state = seed | 0;
draws = 0;
steps = 0;

if (protOut) {
    // CrcTable is a live binding that makeCrcs() reassigns; re-import to read it.
    // REVISION-SPECIFIC: the login block carries nine words — a zero, then the
    // eight archive CRCs makeCrcs() computes (CrcTable.ts:20-35).
    const { CrcTable } = await import('#/cache/CrcTable.js');
    const { default: ServerGameProt } = await import('#/network/game/server/ServerGameProt.js');
    const { default: ServerGameZoneProt } = await import('#/network/game/server/ServerGameZoneProt.js');
    const { default: ClientGameProt } = await import('#/network/game/client/ClientGameProt.js');
    const dump = (cls: any) =>
        Object.entries(cls)
            .filter(([, v]: [string, any]) => v && typeof v === 'object' && typeof v.id === 'number' && typeof v.length === 'number')
            .map(([name, v]: [string, any]) => ({ name, id: v.id, length: v.length }));
    fs.writeFileSync(
        protOut,
        JSON.stringify({ revision: Environment.ENGINE_REVISION, server: dump(ServerGameProt), zone: dump(ServerGameZoneProt), client: dump(ClientGameProt), crcs: [0, ...CrcTable].map(x => x >>> 0) }, null, 1)
    );
}

new TcpServer().start();

const realSetTimeout = globalThis.setTimeout;
let swallow = false;
(globalThis as any).setTimeout = (fn: any, ms?: number, ...args: any[]) => {
    if (swallow) {
        // World.cycle() re-arming itself (World.ts:505): the driver owns the clock.
        return 0 as any;
    }
    return realSetTimeout(fn, ms, ...args);
};

function runCycle(): number {
    const tick = World.currentTick;
    swallow = true;
    try {
        World.cycle();
    } finally {
        swallow = false;
    }
    return tick;
}

const ctrl = net.createServer(sock => {
    sock.setNoDelay(true);
    let pending = '';
    sock.on('data', data => {
        pending += data.toString('ascii');
        let nl: number;
        while ((nl = pending.indexOf('\n')) !== -1) {
            const line = pending.slice(0, nl).trim();
            pending = pending.slice(nl + 1);
            if (line === 'tick') {
                // let socket data that is already readable reach the engine's
                // buffers before the cycle reads them.
                realSetTimeout(() => {
                    const tick = runCycle();
                    flushTrace();
                    sock.write(`ok ${tick} ${draws} ${steps}\n`);
                }, 3);
            } else if (line.startsWith('dbg ')) {
                // debugging aid: evaluate a JS expression with World in scope
                let out: string;
                try {
                    out = JSON.stringify(new Function('World', 'return (' + line.slice(4) + ')')(World), (_k, v) => (typeof v === 'bigint' ? v.toString() : v));
                } catch (err) {
                    out = 'error: ' + (err as Error).message;
                }
                sock.write(`ok ${out}\n`);
            } else if (line === 'draws') {
                sock.write(`ok ${draws}\n`);
            } else if (line === 'quit') {
                sock.write('ok\n');
                // the login / friend / logger workers do not let bun exit on
                // its own
                realSetTimeout(() => process.kill(process.pid, 'SIGKILL'), 20);
            } else {
                sock.write('err unknown command\n');
            }
        }
    });
    sock.on('error', () => {});
});
ctrl.listen(ctrlPort, '127.0.0.1', () => {
    console.log(`DIFF ready ctrl=${ctrlPort} game=${Environment.NODE_PORT} seed=${seed}`);
});
