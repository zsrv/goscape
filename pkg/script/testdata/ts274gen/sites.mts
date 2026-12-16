// Which `throw` statements of the reference the generator's inputs reach:
// every Error made while the suites run is noted with the line that made it.
// report() writes ts274_throw_sites.txt, one line per throw statement a script
// could run into: file:line, how many recorded calls threw there, the
// statement. TestThrowSites_Coverage has the reason for each that none did.
// (TypeErrors of the JavaScript engine have no statement.)
import fs from 'fs';
import path from 'path';

const seen = new Map<string, number>();
const RealError = globalThis.Error;

function note(e: Error) {
    // the first frame with a source file outside this one is the statement
    // (bun lists native frames of the Proxy before it)
    for (const l of (e.stack ?? '').split('\n').slice(1)) {
        if (l.includes('sites.mts') || !/\.m?ts:\d/.test(l)) continue;
        const m = /src\/(engine\/[\w/.]+\.ts):(\d+)/.exec(l);
        if (m) seen.set(`${m[1]}:${m[2]}`, (seen.get(`${m[1]}:${m[2]}`) ?? 0) + 1);
        return;
    }
}

globalThis.Error = new Proxy(RealError, {
    construct(t, args, nt) {
        const e = Reflect.construct(t, args, nt);
        note(e);
        return e;
    },
    apply(t, self, args) {
        const e = Reflect.apply(t as any, self, args);
        note(e);
        return e;
    }
}) as any;

// what a running script can call into
const FILES = ['engine/Inventory.ts', 'engine/entity/EntityList.ts', 'engine/entity/Player.ts', 'engine/entity/Npc.ts'];

export function report(out: string) {
    const dir = 'src/engine/script';
    for (const sub of ['', 'handlers']) {
        for (const f of fs.readdirSync(path.join(dir, sub)).sort()) if (f.endsWith('.ts')) FILES.push(path.posix.join('engine/script', sub, f));
    }
    const lines = ['# file:line, calls that threw there, the statement; Engine-TS 1d25566c, written by ts274gen/sites.mts'];
    for (const f of FILES) {
        fs.readFileSync(path.join('src', f), 'utf8')
            .split('\n')
            .forEach((line, i) => {
                if (!/\bthrow (new )?\w*Error\(/.test(line)) return;
                lines.push(`${f}:${i + 1}\t${seen.get(`${f}:${i + 1}`) ?? 0}\t${line.trim()}`);
            });
    }
    fs.writeFileSync(`${out}/ts274_throw_sites.txt`, lines.join('\n') + '\n');
    console.log(`ts274_throw_sites.txt: ${lines.length - 1} throw statements`);
}
