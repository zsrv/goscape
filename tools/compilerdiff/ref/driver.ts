// driver.ts — the reference side of tools/compilerdiff.
//
//   driver.ts <requests>
//
// Runs Engine-TS's own tools/pack/script/Compiler.ts (which builds the symbols
// and calls the bundled @lostcityrs/runescript) once per request and answers on
// stdout. It is started from a private `engine` directory of links into the
// reference checkout (see ref.go).
//
// The pack step runs that file twice: compileScripts, in the packer, gathers
// the constants and the name tables and sends them to a child process, which is
// the same file again and compiles. This is the child's half, given the task
// the first half would send.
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
// runs them in the one process, which is what makes large batches affordable;
// what the compiler remembers of the last run (.build/script.cache) is removed
// between two.
import fs from 'fs';
import path from 'path';

import Packet from '#/io/Packet.js';
import ScriptFile from '#/engine/script/ScriptFile.js';
import { ScriptOpcode } from '#/engine/script/ScriptOpcode.js';
import IdPack from '#tools/pack/core/IdPack.js';
import { listFilesExt, stripComments } from '#tools/pack/core/Text.js';

// The child's half answers through process.send, which a process nobody
// forked does not have.
const realSend = process.send;
process.env.PACK_COMPILER = '1';
process.send = (() => true) as any;
await import('#tools/pack/script/Compiler.js');
process.send = realSend;
const [compileTask] = process.listeners('message') as ((task: unknown) => void)[];
process.removeListener('message', compileTask);

const src = '../content';
const out = 'data/pack';

// constants is what compileScripts makes of the .constant files.
function constants(): [string, string][] {
    const all: [string, string][] = [];
    for (const file of listFilesExt(`${src}/scripts`, '.constant')) {
        for (const line of stripComments(fs.readFileSync(file, 'utf8'), file)) {
            if (!line || line.startsWith('//')) {
                continue;
            }

            const parts = line.split('=');
            let name = parts[0].trim();
            if (name.startsWith('^')) {
                name = name.substring(1);
            }

            let value = parts[1].trim();
            if (value.startsWith('"') && value.endsWith('"')) {
                value = value.substring(1, value.length - 1);
            }
            all.push([name, value]);
        }
    }
    return all;
}

// The name tables but script.pack, and the constants, are the same for every
// request.
const packs: Record<string, string> = {};
for (const file of fs.readdirSync(`${src}/pack`)) {
    if (file.endsWith('.pack') && file !== 'script.pack') {
        const type = file.slice(0, -'.pack'.length);
        packs[type] = new IdPack(type, `${src}/pack`).load().serialize();
    }
}
const allConstants = constants();

function runCompiler() {
    packs.script = new IdPack('script', `${src}/pack`).load().serialize();
    process.send = (() => true) as any;
    try {
        compileTask({ src, out, constants: allConstants, packs });
    } finally {
        process.send = realSend;
    }
}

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
            // a string's operand is its place among the script's strings
            const operand = s.opcodes[i] === ScriptOpcode.PUSH_CONSTANT_STRING ? JSON.stringify(s.stringOperands[s.intOperands[i]]) : String(s.intOperands[i]);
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
            `SCRIPT ${id} ${s.info.scriptName} key=${s.info.lookupKey} params=[${s.info.parameterTypes}] locals=${s.intLocalCount}/${s.stringLocalCount} args=${s.intArgCount}/${s.stringArgCount} lines=[${Array.from(s.info.pcs, (p: number, i: number) => p + ':' + s.info.lines[i])}] :: ` +
                code.join(' | ') +
                (switches ? ' SWITCH' + switches : '')
        );
    }
    return lines;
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
        fs.rmSync('data/pack/.build', { recursive: true, force: true });
        try {
            runCompiler();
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
    // A header that is not closed has no name, and a name table with such an
    // entry is refused before the compiler has read a source. What the
    // compiler says of the header is the question here.
    fs.writeFileSync('../content/pack/script.pack', (req.pack ?? []).map((name: string, i: number) => (name ? `${i}=${name}\n` : '')).join(''));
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
