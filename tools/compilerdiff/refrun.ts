// refrun.ts — the reference side of tools/compilerdiff. Copied by `compilerdiff` into a worker tree's engine/
// directory (links into the reference Engine-TS) and run there with bun:
//
//   BUILD_SRC_DIR=../content bun run refrun.ts <vectors file> <result file> <share> <shares> <first>
//
// For each vector k of the file with k % shares == share and k >= first it writes the source as
// ../content/scripts/t.rs2, numbers its scripts into ../content/pack/script.pack, runs Engine-TS's own
// runServerCompiler (tools/pack/Compiler.ts — the bundled @lostcityrs/runescript) and appends a record to the
// result file:
//
//   ### <label>
//   === accept | reject | throw
//   <what the compiler printed, the source's path cut to its file name>
//   THROWN: <message>                 (throw)
//   SCRIPT ... / RAW ...              (accept: data/pack/server/script.dat read back with ScriptFile.decode)
//
// The compiler ends a rejected compile with process.exit(1); that is caught here so one process serves many
// sources. `compilerdiff ref -isolate` runs one process per source instead (shares = the number of vectors).
import crypto from 'crypto';
import fs from 'fs';
import path from 'path';
import util from 'util';

import ScriptFile from '#/engine/script/ScriptFile.js';
import Packet from '#/io/Packet.js';
import { runServerCompiler } from '#tools/pack/Compiler.js';

class Exit {
    constructor(readonly code: number) {}
}

function dump(dir: string): string[] {
    const scripts: string[] = [];
    const raws: string[] = [];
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
        const sw = s.switchTables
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
        scripts.push(
            `SCRIPT ${id} ${s.info.scriptName} key=${s.info.lookupKey} params=[${s.info.parameterTypes}] locals=${s.intLocalCount}/${s.stringLocalCount} args=${s.intArgCount}/${s.stringArgCount} lines=[${s.info.pcs.map((p: number, i: number) => p + ':' + s.info.lines[i])}] :: ` +
                code.join(' | ') +
                (sw ? ' SWITCH' + sw : '')
        );
        // the script's bytes without the source path (goscape writes that one relative), and the path's file name
        const name = data.indexOf(0);
        const end = name < 0 ? -1 : data.indexOf(0, name + 1);
        if (end < 0) {
            raws.push(`RAW ${id} ? ?`);
        } else {
            const h = crypto.createHash('sha1');
            h.update(data.subarray(0, name + 1));
            h.update(data.subarray(end));
            raws.push(`RAW ${id} ${h.digest('hex').substring(0, 16)} ${path.posix.basename(Buffer.from(data.subarray(name + 1, end)).toString('latin1'))}`);
        }
    }
    return scripts.concat(raws);
}

const [vectorsFile, resultFile, shareArg, sharesArg, firstArg] = process.argv.slice(2);
const share = parseInt(shareArg);
const shares = parseInt(sharesArg);
const first = parseInt(firstArg ?? '0');

const content = process.env.BUILD_SRC_DIR ?? '../content';
const scriptsDir = path.resolve(`${content}/scripts`) + path.sep;

let text = fs.readFileSync(vectorsFile, 'utf8');
if (!text.startsWith('### ')) {
    // a header before the first record
    const at = text.indexOf('\n### ');
    text = at < 0 ? '' : text.substring(at + 1);
}
const records = text.split('\n### ');
records[0] = records[0].replace(/^### /, '');

const log = console.log;
const exit = process.exit;
for (let k = first; k < records.length; k++) {
    if (k % shares !== share || records[k].trim() === '') {
        continue;
    }
    const nl = records[k].indexOf('\n');
    const label = records[k].substring(0, nl);
    const cut = records[k].indexOf('\n=== ', nl);
    const src = records[k].substring(nl + 1, cut) + '\n';

    fs.writeFileSync(`${content}/scripts/t.rs2`, src);
    const names: string[] = [];
    for (const line of src.split('\n')) {
        if (line.startsWith('[')) {
            const name = line.substring(0, line.indexOf(']') + 1);
            if (!names.includes(name)) {
                names.push(name);
            }
        }
    }
    fs.writeFileSync(`${content}/pack/script.pack`, names.map((n, i) => `${i}=${n}\n`).join(''));
    fs.rmSync('data/pack/server/script.dat', { force: true });
    fs.rmSync('data/pack/server/script.idx', { force: true });

    const printed: string[] = [];
    let verdict = 'accept';
    console.log = (...args: any[]) => {
        printed.push(util.format(...args));
    };
    (process as any).exit = (code?: number) => {
        throw new Exit(code ?? 0);
    };
    try {
        runServerCompiler();
    } catch (e: any) {
        if (e instanceof Exit) {
            verdict = e.code === 1 ? 'reject' : `exit(${e.code})`;
        } else {
            verdict = 'throw';
            printed.push('THROWN: ' + String(e?.message).replace(/\n/g, '\\n'));
        }
    }
    console.log = log;
    (process as any).exit = exit;

    const out: string[] = [];
    for (const chunk of printed) {
        for (const line of chunk.split('\n')) {
            // eslint-disable-next-line no-control-regex
            const clean = line.replace(/\x1b\[[0-9;]*m/g, '').split(scriptsDir).join('');
            if (clean.trim() !== '') {
                out.push(clean);
            }
        }
    }
    if (verdict === 'accept') {
        try {
            out.push(...dump('data/pack'));
        } catch (e: any) {
            out.push('DUMP-THROWN: ' + e.message);
        }
    }
    fs.appendFileSync(resultFile, `### ${label}\n=== ${verdict}\n` + out.map(l => l + '\n').join(''));
}
