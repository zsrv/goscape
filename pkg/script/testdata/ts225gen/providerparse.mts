// node --import tsx gen/providerparse.mts
//
// Runs the reference's ScriptProvider.parse on the packs of
// TestProviderParse_ReferenceBehaviour (pkg/script/provider_test.go), one after
// the other on the one provider, and prints for each: parse's result, which of
// [proc,a] [proc,b] [proc,c] "" (as "_") are known by name afterwards, and the
// name and instruction count of scripts 0 and 1.
import ScriptProvider from '#/engine/script/ScriptProvider.js';
import Packet from '#/io/Packet.js';

const P: any = ScriptProvider;
const be = (n: number) => [(n >> 24) & 255, (n >> 16) & 255, (n >> 8) & 255, n & 255];
const str = (s: string) => [...Buffer.from(s, 'latin1')];
const mk = (name: string) => [...str(name), 0, ...str('t.rs2\0'), 255, 255, 255, 255, 0, 0, 0, 0, 0x15, 0, ...be(1), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1];
const [a, b, c] = ['[proc,a]', '[proc,b]', '[proc,c]'].map(mk);
const cases: [string, number, number[], number[][]][] = [
    ['two good scripts', 2, [a.length, b.length], [a, b]],
    ['second script is a 10-byte blob', 2, [a.length, 10], [c, b.slice(0, 10)]],
    ['reload: one script, another name', 1, [c.length], [c]],
    ['a size of zero is no script', 2, [0, b.length], [b]],
    ['negative size', 2, [a.length, -5], [a]],
    ['dat ends 6 bytes into the second script', 2, [a.length, b.length], [a, b.slice(0, 6)]],
    ['dat ends 6 bytes before the end of the second script', 2, [a.length, b.length], [a, b.slice(0, -6)]],
    ['dat holds no blob at all, size 40', 1, [40], []],
    ['idx has fewer sizes than the dat has entries', 3, [a.length, b.length], [a, b]],
    ['negative entry count', -1, [a.length], [a]],
    ['good pack again', 2, [a.length, b.length], [a, b]]
];
const real = console.error;
for (const [label, entries, sizes, blobs] of cases) {
    const dat = new Packet(new Uint8Array([...be(entries), ...be(P.COMPILER_VERSION), ...blobs.flat()]));
    const idx = new Packet(new Uint8Array([...be(entries), ...sizes.flatMap(be)]));
    let got: string;
    console.error = () => {};
    try {
        got = String(P.parse(dat, idx));
    } catch (err) {
        got = (err as Error).name;
    }
    console.error = real;
    const names = [['[proc,a]', 'a'], ['[proc,b]', 'b'], ['[proc,c]', 'c'], ['', '_']].map(([n, tag]) => (P.getByName(n) ? tag : '')).join('');
    const s = [0, 1].map(id => (P.get(id) ? `"${P.get(id).name}" ${P.get(id).opcodes.length}` : 'none')).join(', ');
    console.log(`${label}: ${got} | ${names} | ${s}`);
}
process.exit(0);
