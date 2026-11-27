// Entry point for the Engine-TS side of tools/serverdiff. setup.sh copies it
// into the private work directory, next to symlinks into the reference tree.
//
// It boots the UNMODIFIED reference engine (src/ is a symlink to the pinned
// tree) but:
//   - replaces Math.random with a seeded mulberry32 stream BEFORE any engine
//     module is loaded, and — once the world has loaded — restarts the stream
//     and re-seeds JavaRandom (the java.util.Random port behind the RANDOM,
//     RANDOMINC and STAT_RANDOM script commands at this pin) from its first
//     number, with the constructor's own expression. pkg/util/random.SetSource
//     does the same on the goscape side, so both servers draw the same
//     numbers as long as they run the same logic in the same order;
//   - makes fs.readdirSync return data/pack/server/maps in name order.
//     GameMap.init (GameMap.ts:63-76 @3c16994c) loads the mapsquares in the
//     order readdirSync lists them, which under bun is the file system's;
//     static npcs get their ids in that order. goscape loads them in name
//     order, so the harness fixes the reference's to the same;
//   - does not start the dev thread (World.createDevThread watches the
//     content tree for edits; nothing here edits it);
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

const realReaddirSync = fs.readdirSync;
(fs as any).readdirSync = function (path: any, ...rest: any[]) {
    const out = (realReaddirSync as any).call(fs, path, ...rest);
    if (typeof path === 'string' && path.replace(/\/$/, '').endsWith('data/pack/server/maps') && Array.isArray(out)) {
        return [...out].sort();
    }
    return out;
};

const { default: JavaRandom } = await import('#/util/JavaRandom.js');

const { default: World } = await import('#/engine/World.js');
const { default: TcpServer } = await import('#/server/tcp/TcpServer.js');
const { default: Environment } = await import('#/util/Environment.js');
const { createWorker } = await import('#/util/WorkerFactory.js');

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


if (Environment.EASY_STARTUP) {
    // app.ts:34-38 — the login, friend and logger servers as worker threads.
    createWorker('./src/login.ts');
    createWorker('./src/friend.ts');
    createWorker('./src/logger.ts');
}

(World as any).createDevThread = () => {};
await World.start(false, false);
// The draws made while loading (JavaRandom's constructor seed among them) are
// not part of the game. Restart the stream, then seed JavaRandom from its
// first number exactly as the constructor would (util/JavaRandom.ts:66-70):
// the run begins with one draw taken, on both servers.
state = seed | 0;
draws = 0;
(JavaRandom as any).setSeed(Math.floor(Math.random() * 2 ** 48));

if (protOut) {
    // At this pin makeCrcs() fills CrcBuffer (nine big-endian words); the
    // CrcTable array is never filled (cache/CrcTable.ts:7-25).
    const { CrcBuffer } = await import('#/cache/CrcTable.js');
    const crcView = new DataView(CrcBuffer.data.buffer, CrcBuffer.data.byteOffset, CrcBuffer.data.byteLength);
    const CrcTable = Array.from({ length: CrcBuffer.data.byteLength / 4 }, (_, i) => crcView.getUint32(i * 4));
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
        // World.cycle() re-arming itself (World.ts:533): the driver owns the clock.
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
