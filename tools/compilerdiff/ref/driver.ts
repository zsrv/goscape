// driver.ts — the reference side of tools/compilerdiff.
//
//   driver.ts <requests>
//
// Runs Engine-TS's own tools/pack/Compiler.ts (runServerCompiler, which builds
// the symbols and calls the bundled @lostcityrs/runescript) once per request
// and answers on stdout. It is started from a private `engine` directory of
// links into the reference checkout (see ref.go), with BUILD_SRC_DIR=../content.
//
// <requests> is a file of JSON lines {label, src (base64), pack (script.pack's
// lines), files ([{name, text (base64)}], the request's other files below
// ../content/scripts — a .macro file, say — there for this request only)}.
// For each one: ../content/scripts/t.rs2 and ../content/pack/script.pack
// are written, the compiler runs, and one JSON line {label, verdict, out} is
// written to stdout:
//
//   accept   out = the compiler's diagnostics (warnings), then the scripts it
//                  wrote to data/pack/server/script.dat, read back with
//                  Engine-TS's ScriptFile.decode
//   reject   out = its diagnostics (the compiler ended with process.exit(1))
//   throw    out = the lines of the message of the Error that left it
//
// The compiler's own console output is captured, never forwarded. A request
// file of one request gives the compiler a process of its own; more than one
// runs them in the one process (the pack step's file cache is cleared between
// two), which is what makes large batches affordable.
import fs from 'fs';
import path from 'path';

import Packet from '#/io/Packet.js';
import ScriptFile from '#/engine/script/ScriptFile.js';
import { runServerCompiler } from '#tools/pack/Compiler.js';

class Exit {
    constructor(readonly code: number) {}
}

// a diagnostic, or the NOTE naming the macro a diagnostic was expanded from
const diagnostic = /^(?:[^\n]*\/)?([^/:\n]+\.(?:rs2|macro)):(\d+:\d+: [A-Z_]+: [^\n]*)$/;

function diagnostics(printed: string[]): string[] {
    const out: string[] = [];
    for (const line of printed.join('\n').split('\n')) {
        const m = diagnostic.exec(line.replace(/\x1b\[[0-9;]*m/g, ''));
        if (m) {
            out.push(m[1] === 't.rs2' ? m[2] : `${m[1]}:${m[2]}`);
        }
    }
    return out;
}

function dump(dir: string): string[] {
    const lines: string[] = [];
    const dat = Packet.load(`${dir}/server/script.dat`);
    const idx = Packet.load(`${dir}/server/script.idx`);
    const entries = dat.g4s();
    idx.pos += 4;
    dat.g4s();
    for (let id = 0; id < entries; id++) {
        const size = idx.g4s();
        if (size === 0) {
            continue;
        }
        const data = new Uint8Array(size);
        dat.gdata(data, 0, size);
        const s = ScriptFile.decode(id, new Packet(data));
        if (s.info.scriptName.startsWith('[command')) {
            continue;
        }
        const code: string[] = [];
        for (let i = 0; i < s.opcodes.length; i++) {
            const operand = typeof s.stringOperands[i] !== 'undefined' ? JSON.stringify(s.stringOperands[i]) : String(s.intOperands[i]);
            code.push(s.opcodes[i] + ':' + operand);
        }
        const switches = s.switchTables
            .map(
                (t: any) =>
                    '{' +
                    Object.keys(t)
                        .map(Number)
                        .sort((a, b) => a - b)
                        .map(k => `${k}->${t[k]}`)
                        .join(',') +
                    '}'
            )
            .join('');
        lines.push(
            `SCRIPT ${id} ${s.info.scriptName} key=${s.info.lookupKey} params=[${s.info.parameterTypes}] locals=${s.intLocalCount}/${s.stringLocalCount} args=${s.intArgCount}/${s.stringArgCount} lines=[${s.info.pcs.map((p: number, i: number) => p + ':' + s.info.lines[i])}] :: ` +
                code.join(' | ') +
                (switches ? ' SWITCH' + switches : '')
        );
    }
    return lines;
}

let clearFsCache: (() => void) | undefined;
try {
    clearFsCache = (await import('#tools/pack/FsCache.js')).clearFsCache;
} catch {
    // this pin's pack step keeps no file cache
}

const realExit = process.exit;
const realConsole = { log: console.log, error: console.error, warn: console.warn, info: console.info, debug: console.debug };
const realWrite = { out: process.stdout.write, err: process.stderr.write };

function compile(): { verdict: string; out: string[] } {
    const printed: string[] = [];
    const capture = (...args: any[]) => {
        printed.push(args.map(a => (typeof a === 'string' ? a : String(a))).join(' '));
    };
    console.log = console.error = console.warn = console.info = console.debug = capture;
    process.stdout.write = process.stderr.write = ((chunk: any) => {
        printed.push(String(chunk).replace(/\n$/, ''));
        return true;
    }) as any;
    process.exit = ((code?: number) => {
        throw new Exit(code ?? 0);
    }) as any;
    try {
        fs.rmSync('data/pack/server/script.dat', { force: true });
        fs.rmSync('data/pack/server/script.idx', { force: true });
        clearFsCache?.();
        try {
            runServerCompiler();
        } catch (e: any) {
            if (e instanceof Exit) {
                return e.code === 1 ? { verdict: 'reject', out: diagnostics(printed) } : { verdict: `exit(${e.code})`, out: diagnostics(printed) };
            }
            return { verdict: 'throw', out: String(e?.message ?? e).split('\n').filter(l => l !== '') };
        }
        return { verdict: 'accept', out: diagnostics(printed).concat(dump('data/pack')) };
    } finally {
        Object.assign(console, realConsole);
        process.stdout.write = realWrite.out;
        process.stderr.write = realWrite.err;
        process.exit = realExit;
    }
}

type File = { name: string; text: string };

// byName is the order goscape walks a tree in: a directory's entries by name.
function byName(a: string, b: string): number {
    const [x, y] = [a.split('/'), b.split('/')];
    for (let i = 0; i < Math.min(x.length, y.length); i++) {
        if (x[i] !== y[i]) {
            return Buffer.compare(Buffer.from(x[i]), Buffer.from(y[i]));
        }
    }
    return x.length - y.length;
}

// listed is the order the compiler finds the given files in (its walkTopDown).
function listed(names: string[]): string[] {
    const walk = (dir: string): string[] => fs.readdirSync(`../content/scripts/${dir}`, { withFileTypes: true }).flatMap(e => (e.isDirectory() ? walk(`${dir}${e.name}/`) : [`${dir}${e.name}`]));
    return walk('').filter(name => names.includes(name));
}

// placeFiles writes a request's other files below ../content/scripts and
// returns their names. The compiler reads the macro files in the order the
// runtime lists them: by name under node, as the file system has them under
// bun. They are written in an order that makes the two the same — file
// systems list the oldest entry first (btrfs) or the newest (tmpfs) — so that
// a request has one answer, and it is the one for goscape's order.
function placeFiles(files: File[]): string[] {
    const sorted = files.toSorted((a, b) => byName(a.name, b.name));
    const names = sorted.map(f => f.name);
    for (const order of [sorted, sorted.toReversed()]) {
        for (const f of order) {
            const file = `../content/scripts/${f.name}`;
            fs.mkdirSync(path.dirname(file), { recursive: true });
            fs.writeFileSync(file, Buffer.from(f.text, 'base64'));
        }
        if (listed(names).join('\n') === names.join('\n')) {
            return names;
        }
        removeFiles(names);
    }
    throw new Error(`the work directory's file system does not list ${names.join(', ')} by name, in whichever order they are made`);
}

// removeFiles removes the files and the directories made for them.
function removeFiles(names: string[]) {
    for (const name of names) {
        fs.rmSync(`../content/scripts/${name}`, { force: true });
        for (let dir = path.dirname(name); dir !== '.'; dir = path.dirname(dir)) {
            try {
                fs.rmdirSync(`../content/scripts/${dir}`);
            } catch {
                // another file of the request is still in it
            }
        }
    }
}

// answer writes a line to stdout, all of it: one write to a pipe takes what
// the pipe has room for, and a script of a few thousand instructions is more.
function answer(line: string) {
    const bytes = Buffer.from(line);
    for (let at = 0; at < bytes.length; ) {
        try {
            at += fs.writeSync(1, bytes, at);
        } catch (e: any) {
            if (e?.code !== 'EAGAIN') {
                throw e;
            }
        }
    }
}

for (const line of fs.readFileSync(process.argv[2], 'utf8').split('\n')) {
    if (line === '') {
        continue;
    }
    const req = JSON.parse(line);
    fs.writeFileSync('../content/scripts/t.rs2', Buffer.from(req.src, 'base64'));
    const files = placeFiles(req.files ?? []);
    fs.writeFileSync('../content/pack/script.pack', (req.pack ?? []).map((name: string, i: number) => `${i}=${name}\n`).join(''));
    let res: { verdict: string; out: string[] };
    try {
        res = compile();
    } catch (e: any) {
        res = { verdict: 'throw', out: ['DUMP: ' + String(e?.message ?? e).split('\n')[0]] };
    }
    removeFiles(files);
    answer(JSON.stringify({ label: req.label, ...res }) + '\n');
}
realExit(0);
