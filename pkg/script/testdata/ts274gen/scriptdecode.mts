// node --import tsx gen/scriptdecode.mts <file of hex lines>
//
// Runs the reference's ScriptFile.decode (src/engine/script/ScriptFile.ts) on
// every line and prints "<hex>\t<result>": the decoded script, every field of
// it, or "throw" (the error goes to stderr). Holes in the operand arrays —
// decode assigns intOperands[i] or stringOperands[i], never both — are
// printed as 0 and the empty string, which is how goscape holds them.
// The output is pkg/script/testdata/ts274_scriptdecode.txt.
import fs from 'fs';
import ScriptFile from '#/engine/script/ScriptFile.js';
import Packet from '#/io/Packet.js';

const hex = (s: string) => Buffer.from(s, 'latin1').toString('hex');
for (const line of fs.readFileSync(process.argv[2], 'utf8').split('\n')) {
    if (line === '') continue;
    let out: string;
    try {
        const s = ScriptFile.decode(0, new Packet(new Uint8Array(Buffer.from(line, 'hex'))));
        const n = s.opcodes.length;
        const dense = <T>(a: T[], d: T) => Array.from({ length: n }, (_, i) => (a[i] === undefined ? d : a[i]));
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
            'ints=' + dense(s.intOperands, 0).join(','),
            'strs=' + dense(s.stringOperands, '').map(hex).join(',')
        ].join(' ');
    } catch (err) {
        console.error(line.slice(0, 40), (err as Error).name + ': ' + (err as Error).message);
        out = 'throw';
    }
    console.log(line + '\t' + out);
}
