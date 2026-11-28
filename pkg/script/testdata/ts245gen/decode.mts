// Reference vectors for goscape's script LOADER: what Engine-TS (rev-245.2 pin,
// 3c16994c) makes of script blobs and script packs that are not well formed.
//
//     bun run gen/decode.mts <blobs.txt> <ts245_decode_vectors.txt>
//     bun run gen/decode.mts --packs <packs.txt> <ts245_scriptpack_vectors.txt>
//
// (copy this directory into an Engine-TS checkout at the pin as `gen/`; see
// harness.mts). The inputs are written by goscape's own tests:
// GOSCAPE_DECODE_CORPUS_OUT / GOSCAPE_SCRIPTPACK_CORPUS_OUT with
// `go test ./pkg/script/ -run 'TestDecode_ReferenceVectors|TestProviderLoad_ReferenceVectors'`.
//
// Blob mode: one hex blob per line in, `<hex>\t<verdict>` out, the verdict
// being what ScriptFile.decode(0, new Packet(bytes)) did: `throw min` /
// `throw trailer` (its two own errors), `throw range` (a DataView read past
// the end: RangeError), or every field of the script it returned.
//
// Pack mode: one `<idx hex> <dat hex>` per line in. ScriptProvider.parse is
// called on a provider that already holds one known script, and the line out
// says what parse returned (or threw past its own try/catch, or that it
// called printFatalError, which exits the process) and what the provider
// holds afterwards.
import fs from 'fs';

import World from '#/engine/World.js';
import ScriptFile from '#/engine/script/ScriptFile.js';
import ScriptProvider from '#/engine/script/ScriptProvider.js';
import Packet from '#/io/Packet.js';

void World; // engine modules load after World (see harness.mts)

const hex = (s: string) => Array.from(s, c => c.charCodeAt(0).toString(16).padStart(2, '0')).join('');
const unhex = (s: string) => Uint8Array.from(s.match(/../g) ?? [], b => parseInt(b, 16));

function describe(script: ScriptFile): string {
    const info = script.info;
    const tables = script.switchTables.map(table => {
        const keys = Object.keys(table).map(Number).sort((a, b) => a - b);
        return keys.length ? keys.map(k => `${k}:${(table as any)[k]}`).join(',') : '-';
    });
    const instrs = script.opcodes.map((op, i) => (script.stringOperands[i] !== undefined ? `${op}:s${hex(script.stringOperands[i])}` : `${op}:${script.intOperands[i]}`));
    const lines = [-1, 0, 1, 3, script.opcodes.length].map(pc => String(script.lineNumber(pc)));
    return (
        `ok n=${hex(script.name)} s=${hex(info.sourceFilePath)} f=${hex(script.fileName ?? '')} k=${info.lookupKey} p=${info.parameterTypes.join(',')}` +
        ` l=${info.pcs.map((pc, i) => `${pc}:${info.lines[i]}`).join(',')}` +
        ` c=${script.intLocalCount},${script.stringLocalCount},${script.intArgCount},${script.stringArgCount}` +
        ` w=${tables.join(';')} i=${instrs.join(',')} ln=${lines.join(',')}`
    );
}

function thrown(err: any): string {
    if (err instanceof RangeError) return 'throw range';
    if (err?.message === 'Invalid script file (minimum length)') return 'throw min';
    if (err?.message === 'Invalid script file (bad trailer pos)') return 'throw trailer';
    return `throw ? ${err?.constructor?.name}: ${err?.message}`;
}

const header = (what: string) =>
    `# ${what}\n# RUN on Engine-TS 3c16994c (the rev-245.2 pin) under bun by pkg/script/testdata/ts245gen/decode.mts.\n`;

if (process.argv[2] !== '--packs') {
    const [input, output] = process.argv.slice(2);
    let out = header('One script blob per line (hex), a tab, and what ScriptFile.decode made of it.');
    for (const line of fs.readFileSync(input, 'utf8').split('\n').slice(0, -1)) {
        let verdict: string;
        try {
            verdict = describe(ScriptFile.decode(0, new Packet(unhex(line))));
        } catch (err) {
            verdict = thrown(err);
        }
        out += `${line}\t${verdict}\n`;
    }
    fs.writeFileSync(output, out);
    process.exit(0);
}

// ---- packs ------------------------------------------------------------------
const [input, output] = process.argv.slice(3);
const P: any = ScriptProvider;

// a provider that already holds one script, as after an earlier good load
function prime() {
    const old = new ScriptFile(0);
    old.info.scriptName = '[proc,old]';
    old.info.lookupKey = 77;
    P.scripts = [old];
    P.scriptNames = new Map([['[proc,old]', 0]]);
    P.scriptLookup = new Map([[77, old]]);
}

function holds(): string {
    const names = [...P.scriptNames.entries()].map(([name, id]: [string, number]) => `${hex(name)}=${id}`).sort();
    const keys = [...P.scriptLookup.entries()].map(([key, script]: [number, ScriptFile]) => `${key}=${script.id}`).sort();
    const ids = P.scripts.map((s: ScriptFile | undefined, id: number) => (s ? id : -1)).filter((id: number) => id >= 0);
    return `scripts=${P.scripts.length}[${ids.join(',')}] names=${names.join(',')} keys=${keys.join(',')}`;
}

class Fatal extends Error {}
const exit = process.exit;
const quiet = { error: console.error, log: console.log };
let out = header('One script pack per line (idx hex, dat hex), a tab, what ScriptProvider.parse did with it\n# on a provider holding one script ([proc,old], key 77), a tab, what the provider holds afterwards.');
for (const line of fs.readFileSync(input, 'utf8').split('\n').slice(0, -1)) {
    const [idx, dat] = line.split(' ');
    prime();
    let verdict: string;
    (process as any).exit = () => {
        throw new Fatal();
    };
    console.error = console.log = () => {};
    try {
        verdict = `return ${ScriptProvider.parse(new Packet(unhex(dat)), new Packet(unhex(idx)))}`;
    } catch (err) {
        verdict = err instanceof Fatal ? 'fatal' : `uncaught ${(err as any)?.constructor?.name}`;
    }
    (process as any).exit = exit;
    console.error = quiet.error;
    console.log = quiet.log;
    out += `${line}\t${verdict}\t${holds()}\n`;
}
fs.writeFileSync(output, out);
process.exit(0);
