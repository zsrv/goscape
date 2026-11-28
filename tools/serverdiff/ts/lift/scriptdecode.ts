// The reference's script loader RUN on arbitrary bytes, for the differential
// test of goscape's pkg/script (TestDecodeMatchesScriptFileDecode,
// TestParseMatchesScriptProviderParse).
//
//   cd $SERVERDIFF_WORK/ts && bun run lift/scriptdecode.ts decode <in> <out>
//   cd $SERVERDIFF_WORK/ts && bun run lift/scriptdecode.ts parse  <in> <out>
//
// decode: <in> has one script per line, in hex; <out> gets one line each —
//   what ScriptFile.decode (ScriptFile.ts:59-130 @e1dea19f) made of it, or
//   "throw <message>".
// parse:  <in> has "<script.dat hex> <script.idx hex>" per line ("-" for an
//   empty file); <out> gets what ScriptProvider.parse (ScriptProvider.ts:41-88)
//   did: "return <n> scripts <id:name hex,…>", "throw <message>" for an
//   exception that escapes parse, or "exit <code>" for printFatalError.
import fs from 'fs';

await import('#/engine/World.js'); // first: the engine's modules import each other through it
const { default: ScriptFile } = await import('#/engine/script/ScriptFile.js');
const { default: ScriptProvider } = await import('#/engine/script/ScriptProvider.js');
const { default: Packet } = await import('#/io/Packet.js');

const hex = (s: string) => Buffer.from(s, 'latin1').toString('hex');
const unhex = (s: string) => (s === '-' ? new Uint8Array(0) : new Uint8Array(Buffer.from(s, 'hex')));

function describe(script: any): string {
    const sw = script.switchTables.map((t: any) =>
        Object.entries(t)
            .map(([k, v]) => [Number(k), v as number])
            .sort((a, b) => a[0] - b[0])
    );
    const ints: (number | null)[] = [];
    const strs: (string | null)[] = [];
    for (let i = 0; i < script.opcodes.length; i++) {
        ints.push(script.intOperands[i] === undefined ? null : script.intOperands[i]);
        strs.push(script.stringOperands[i] === undefined ? null : hex(script.stringOperands[i]));
    }
    return JSON.stringify({
        name: hex(script.info.scriptName),
        src: hex(script.info.sourceFilePath),
        key: script.info.lookupKey,
        params: script.info.parameterTypes,
        pcs: script.info.pcs,
        lines: script.info.lines,
        locals: [script.intLocalCount, script.stringLocalCount, script.intArgCount, script.stringArgCount],
        sw,
        ops: script.opcodes,
        ints,
        strs
    });
}

const [mode, inPath, outPath] = process.argv.slice(2);
const out: string[] = [];
const realExit = process.exit;
const realError = console.error;
const realLog = console.log;
for (const line of fs.readFileSync(inPath, 'ascii').split('\n')) {
    if (!line) {
        continue;
    }
    if (mode === 'decode') {
        try {
            out.push(describe(ScriptFile.decode(0, new Packet(unhex(line)))));
        } catch (err) {
            out.push('throw ' + (err as Error).message);
        }
        continue;
    }
    const [dat, idx] = line.split(' ');
    console.error = () => {};
    console.log = () => {};
    (process as any).exit = (code: number) => {
        throw { exit: code };
    };
    // a parse that fails must leave the previous tables alone: load a marker first
    (ScriptProvider as any).scripts = ['marker'];
    try {
        const n = ScriptProvider.parse(new Packet(unhex(dat)), new Packet(unhex(idx)));
        const scripts = (ScriptProvider as any).scripts as any[];
        if (n === -1) {
            out.push('return -1 tables ' + (scripts.length === 1 && scripts[0] === 'marker' ? 'kept' : 'REPLACED'));
        } else {
            const names: string[] = [];
            scripts.forEach((s, id) => names.push(id + ':' + hex(s.info.scriptName)));
            const byName = [...((ScriptProvider as any).scriptNames as Map<string, number>).entries()].map(([k, v]) => hex(k) + '=' + v).sort();
            const byKey = [...((ScriptProvider as any).scriptLookup as Map<number, any>).entries()].map(([k, v]) => k + '=' + hex(v.info.scriptName)).sort();
            out.push(`return ${n} slots ${scripts.length} scripts ${names.join(',')} names ${byName.join(',')} keys ${byKey.join(',')}`);
        }
    } catch (err: any) {
        out.push(err && typeof err.exit === 'number' ? 'exit ' + err.exit : 'throw ' + (err as Error).message);
    }
    (process as any).exit = realExit;
    console.error = realError;
    console.log = realLog;
}
fs.writeFileSync(outPath, out.join('\n') + '\n');
realExit(0);
