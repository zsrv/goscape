// Runs Engine-TS's own NameMap.loadPack and the two loop shapes CompilerSymbols.ts
// applies to its result (npc/obj: every slot written; the others: `if (!x[i]) continue`)
// over pack files given on the command line. Prints one JSON object per file:
// the file's own text, the length of the array, and the two renderings.
//
// To run (Engine-TS 3c16994c): from the engine checkout, or a directory of
// symbolic links to it,
//
//     bun run <this file> <pack files> > expected.jsonl
//
// expected.jsonl here is that output for the seven files it embeds;
// TestLoad_ReferenceLoadPack replays it.
import fs from 'fs';
import { loadPack } from '#tools/pack/NameMap.js';

for (const path of process.argv.slice(2)) {
    const names = loadPack(path);
    let every = '';
    for (let i = 0; i < names.length; i++) every += `${i}\t${names[i]}\n`;
    let skip = '';
    for (let i = 0; i < names.length; i++) {
        if (!names[i]) continue;
        skip += `${i}\t${names[i]}\n`;
    }
    console.log(JSON.stringify({ file: path.substring(path.lastIndexOf('/') + 1), src: fs.readFileSync(path, 'latin1'), length: names.length, every, skip }));
}
