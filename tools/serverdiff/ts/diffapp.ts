// Entry point for the Engine-TS side of tools/serverdiff. setup.sh copies it
// into the private work directory, next to symlinks into the reference tree.
//
// It boots the UNMODIFIED reference engine (src/ is a symlink to the pinned
// tree) but:
//   - replaces Math.random with a seeded mulberry32 stream BEFORE any engine
//     module is loaded, and routes JavaRandom.nextDouble through the same
//     stream, so every random draw the engine makes comes from one sequence
//     that the goscape side reproduces number for number;
//   - starts the world with startCycle=false and runs World.cycle() only when
//     the control connection says "tick", swallowing the setTimeout that
//     cycle() uses to re-arm itself.
//
// Control protocol (one text line per command, on DIFF_CTRL_PORT):
//   tick        -> "ok <tick just run> <total random draws so far>"
//   draws       -> "ok <total random draws so far>"
//   quit        -> process exits
import fs from 'fs';
import net from 'net';
import { Worker } from 'worker_threads';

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

// REVISION-SPECIFIC (2e3bcf43): GameMap.init lists data/pack/server/maps with
// fs.readdirSync (GameMap.ts:66) and loads the mapsquares — and so numbers the
// static npcs — in whatever order that returns. Under bun that is the
// directory's own order (on the reference tree as packed: map-pack order);
// under node it is sorted by name. goscape loads them sorted by name. The
// listing of that one directory is sorted here so both servers number the
// static npcs alike; nothing else about the reference is changed.
const realReaddirSync = fs.readdirSync;
(fs as any).readdirSync = function (path: any, ...rest: any[]) {
    const out = (realReaddirSync as any).call(fs, path, ...rest);
    if (typeof path === 'string' && /server\/maps\/?$/.test(path) && Array.isArray(out)) {
        out.sort();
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
    // app.ts:33-37 — the login, friend and logger servers as worker threads.
    new Worker(new URL('./src/login.ts', import.meta.url));
    new Worker(new URL('./src/friend.ts', import.meta.url));
    new Worker(new URL('./src/logger.ts', import.meta.url));
}

await World.start(false, false);
state = seed | 0;
draws = 0;

if (protOut) {
    // REVISION-SPECIFIC (2e3bcf43): the archive CRCs are the nine big-endian
    // words of CrcBuffer (cache/CrcTable.ts:4-18), filled by makeCrcs().
    const { CrcBuffer } = await import('#/cache/CrcTable.js');
    const crcView = new DataView(CrcBuffer.data.buffer, CrcBuffer.data.byteOffset, CrcBuffer.data.byteLength);
    const CrcTable = Array.from({ length: CrcBuffer.data.length / 4 }, (_, i) => crcView.getUint32(i * 4));
    const { default: ServerGameProt } = await import('#/network/game/server/ServerGameProt.js');
    const { default: ServerGameZoneProt } = await import('#/network/game/server/ServerGameZoneProt.js');
    const { default: ClientGameProt } = await import('#/network/game/client/ClientGameProt.js');
    const dump = (cls: any) =>
        Object.entries(cls)
            .filter(([, v]: [string, any]) => v && typeof v === 'object' && typeof v.id === 'number' && typeof v.length === 'number')
            .map(([name, v]: [string, any]) => ({ name, id: v.id, length: v.length }));
    fs.writeFileSync(
        protOut,
        JSON.stringify({ revision: Environment.ENGINE_REVISION, server: dump(ServerGameProt), zone: dump(ServerGameZoneProt), client: dump(ClientGameProt), crcs: [...CrcTable].map(x => x >>> 0) }, null, 1)
    );
}

new TcpServer().start();

const realSetTimeout = globalThis.setTimeout;
let swallow = false;
(globalThis as any).setTimeout = (fn: any, ms?: number, ...args: any[]) => {
    if (swallow) {
        // World.cycle() re-arming itself (World.ts:505 @2e3bcf43): the driver owns the clock.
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
                    sock.write(`ok ${tick} ${draws}\n`);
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
                realSetTimeout(() => process.exit(0), 20);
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
