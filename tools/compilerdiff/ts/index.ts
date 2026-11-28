// index.ts <sources.jsonl> <scratch dir> — run from the reference `engine` directory with bun:
//
//     cd $GOSCAPE_REF245_DIR && bun run <repo>/tools/compilerdiff/ts/index.ts <work>/<name>.src.jsonl <scratch dir> > ts-index.jsonl
//
// For each source of a compilerdiff batch, print the runescript.sym Engine-TS writes for it starting from no
// script.pack — {"label", "sym"} or {"label", "err"} — using the reference's own loadFileFull (tools/pack/Parse.ts)
// and loadPack (tools/pack/NameMap.ts); the few lines between them are copied from crawlConfigNames and
// PackFile.save (tools/pack/PackFile.ts, PackFileBase.ts) and generateCompilerSymbols (tools/pack/CompilerSymbols.ts).
// `compilerdiff index` prints the same from the tool's port of all that (tree.go, tsScriptIndex): the two outputs
// must be equal.
import fs from 'fs';
const eng = process.cwd();
const { loadFileFull } = await import(eng + '/tools/pack/Parse.ts');
const { loadPack } = await import(eng + '/tools/pack/NameMap.ts');

const [sourcesPath, scratch] = process.argv.slice(2);
fs.mkdirSync(scratch, { recursive: true });
for (const text of fs.readFileSync(sourcesPath, 'utf8').split('\n')) {
    if (!text) continue;
    const source = JSON.parse(text);
    const files: { name: string; src: string }[] = source.files ?? [{ name: 't.rs2', src: source.src ?? '' }];
    const names: string[] = [];
    let err = '';
    for (const file of files) {
        const path = `${scratch}/${file.name.replaceAll('/', '_')}`;
        fs.writeFileSync(path, file.src);
        let lines: string[];
        try {
            lines = loadFileFull(path);
        } catch (e: any) {
            err = e.message.replace(path, file.name);
            break;
        }
        // crawlConfigNames(ext, includeBrackets = true)
        for (let i = 0; i < lines.length; i++) {
            const line = lines[i];
            if (line.startsWith('[')) {
                const name = line.substring(0, line.indexOf(']') + 1);
                if (names.indexOf(name) === -1) {
                    names.push(name);
                }
            }
        }
    }
    if (err) {
        console.log(JSON.stringify({ label: source.label, sym: '', err }));
        continue;
    }
    // regenScriptPack on an empty pack, then PackFile.save
    const pack = new Map<number, string>();
    let max = 0;
    for (let i = 0; i < names.length; i++) {
        pack.set(max++, names[i]);
    }
    const packPath = `${scratch}/script.pack`;
    fs.writeFileSync(
        packPath,
        Array.from(pack.entries())
            .sort((a, b) => a[0] - b[0])
            .map(([id, name]) => `${id}=${name}`)
            .join('\n') + '\n'
    );
    // generateCompilerSymbols
    let scriptSymbols = '';
    const scripts = loadPack(packPath);
    for (let i = 0; i < scripts.length; i++) {
        if (!scripts[i]) {
            continue;
        }
        scriptSymbols += `${i}\t${scripts[i]}\n`;
    }
    console.log(JSON.stringify({ label: source.label, sym: scriptSymbols }));
}
