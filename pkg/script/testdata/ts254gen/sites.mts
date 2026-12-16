// Which `throw` statements of the reference the generator's inputs reach:
// every Error made while the suites run is noted with the line that made it,
// and report() lists the throw statements a script can run into that none was
// made at. (TypeErrors of the JavaScript engine have no statement.)
import fs from 'fs';
import path from 'path';

const seen = new Set<string>();
const RealError = globalThis.Error;

function note(e: Error) {
    // the first frame with a source file outside this one is the statement
    // (bun lists native frames of the Proxy before it)
    for (const l of (e.stack ?? '').split('\n').slice(1)) {
        if (l.includes('sites.mts') || !/\.m?ts:\d/.test(l)) continue;
        const m = /src\/(engine\/[\w/.]+\.ts):(\d+)/.exec(l);
        if (m) seen.add(`${m[1]}:${m[2]}`);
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

export function report() {
    const dir = 'src/engine/script';
    for (const sub of ['', 'handlers']) {
        for (const f of fs.readdirSync(path.join(dir, sub)).sort()) if (f.endsWith('.ts')) FILES.push(path.posix.join('engine/script', sub, f));
    }
    let all = 0;
    const missed: string[] = [];
    for (const f of FILES) {
        fs.readFileSync(path.join('src', f), 'utf8')
            .split('\n')
            .forEach((line, i) => {
                if (!/\bthrow (new )?\w*Error\(/.test(line)) return;
                all++;
                if (!seen.has(`${f}:${i + 1}`)) missed.push(`${f}:${i + 1}  ${line.trim()}`);
            });
    }
    console.log(`throw statements: ${all}, not reached: ${missed.length}`);
    for (const m of missed) console.log('  ' + m);
}
