// node --import tsx gen/linenumber.mts
//
// What a script error's backtrace prints for a line: `${script.lineNumber(pc)}`
// (src/engine/script/ScriptRunner.ts, src/engine/script/ScriptFile.ts), for
// scripts decoded by the reference's ScriptFile.decode from blobs with the
// line tables below, at the pcs below. Prints "<hex of the blob>\t<pc>=<text>
// <pc>=<text> ...". The output is pkg/script/testdata/ts245_linenumber.txt.
import ScriptFile from '#/engine/script/ScriptFile.js';
import Packet from '#/io/Packet.js';

const be = (v: number, n: number) => Array.from({ length: n }, (_, i) => (v >>> (8 * (n - 1 - i))) & 0xff);
// [proc,l] in t.rs2, no trigger, no parameters, the line table, `return`, the trailer
const blob = (table: [number, number][]) =>
    new Uint8Array([
        ...Buffer.from('[proc,l]\0t.rs2\0', 'latin1'),
        0xff, 0xff, 0xff, 0xff, 0,
        ...be(table.length, 2),
        ...table.flatMap(([pc, line]) => [...be(pc, 4), ...be(line, 4)]),
        0, 21, 0,
        ...be(1, 4), 0, 0, 0, 0, 0, 0, 0, 0, 0,
        0, 1
    ]);

const tables: [number, number][][] = [
    [],
    [[0, 10]],
    [[0, 10], [5, 11], [12, 12], [20, 13]],
    [[3, 7], [9, 8]],                         // a first entry above pc 0
    [[0, -1]],                                // a line of 0xffffffff
    [[0, 10], [4, -2147483648], [8, 2147483647]],
    [[-1, 5], [0, 6]],                        // a pc of 0xffffffff
    [[0, 10], [-1, 11], [6, 12]],             // ... in the middle
    [[5, 1], [0, 2]],                         // out of order
    [[2147483647, 3]],
    [[-2147483648, 4]]
];
const pcs = [-2, -1, 0, 1, 4, 5, 8, 12, 19, 20, 999, 2147483647];
for (const table of tables) {
    const data = blob(table);
    const script = ScriptFile.decode(0, new Packet(data));
    console.log(Buffer.from(data).toString('hex') + '\t' + pcs.map(pc => `${pc}=${script.lineNumber(pc)}`).join(' '));
}
