// node --import tsx gen/scriptdecode.mts <file of hex lines>
//
// Runs the reference's ScriptFile.decode (src/engine/script/ScriptFile.ts) on
// every line and prints "<hex>\t<result>": the decoded script, every field of
// it, or "throw" (the error goes to stderr). goscape holds both operands for
// every instruction, 0 or the empty string where the script has none; decode
// packs the strings densely and gives the instruction their index (@6a3536c5).
// The output is pkg/script/testdata/ts245_scriptdecode.txt.
import fs from 'fs';
import ScriptFile from '#/engine/script/ScriptFile.js';
import { ScriptOpcode } from '#/engine/script/ScriptOpcode.js';
import Packet from '#/io/Packet.js';

const hex = (s: string) => Buffer.from(s, 'latin1').toString('hex');
for (const line of fs.readFileSync(process.argv[2], 'utf8').split('\n')) {
    if (line === '') continue;
    let out: string;
    try {
        const s = ScriptFile.decode(0, new Packet(new Uint8Array(Buffer.from(line, 'hex'))));
        const n = s.opcodes.length;
        const isStr = (i: number) => s.opcodes[i] === ScriptOpcode.PUSH_CONSTANT_STRING;
        const at = <T>(f: (i: number) => T) => Array.from({ length: n }, (_, i) => f(i));
        out = [
            'ok',
            'name=' + hex(s.info.scriptName),
            'src=' + hex(s.info.sourceFilePath),
            'key=' + s.info.lookupKey,
            'params=' + s.info.parameterTypes.join(','),
            'pcs=' + s.info.pcs.join(','),
            'lines=' + s.info.lines.join(','),
            'locals=' + [s.intLocalCount, s.stringLocalCount, s.intArgCount, s.stringArgCount].join(','),
            'switch=' + s.switchTables.map(t => Object.entries(t).map(([k, v]) => k + ':' + v).sort().join(' ')).join('|'),
            'n=' + n,
            'ops=' + s.opcodes.join(','),
            'ints=' + at(i => (isStr(i) ? 0 : s.intOperands[i])).join(','),
            'strs=' + at(i => hex(isStr(i) ? s.stringOperands[s.intOperands[i]] : '')).join(',')
        ].join(' ');
    } catch (err) {
        console.error(line.slice(0, 40), (err as Error).name + ': ' + (err as Error).message);
        out = 'throw';
    }
    console.log(line + '\t' + out);
}
