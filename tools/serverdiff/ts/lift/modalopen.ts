// Player.openMainModal / openChatModal / openSideModal / openMainSideModal
// (Player.ts @8a984057), lifted verbatim out of the reference file and run on
// a stub player, to learn how many IF_CLOSE packets each writes — and when —
// for every combination of modals already open.
//
//   cd $SERVERDIFF_WORK/ts && node --import tsx lift/modalopen.ts
import fs from 'fs';

const src = fs.readFileSync('src/engine/entity/Player.ts', 'utf8');
function method(name: string): string {
    const start = src.indexOf(`\n    ${name}(`);
    if (start < 0) throw new Error('no method ' + name);
    let depth = 0;
    for (let i = src.indexOf('{', start); i < src.length; i++) {
        if (src[i] === '{') depth++;
        if (src[i] === '}' && --depth === 0) return src.slice(start + 1, i + 1);
    }
    throw new Error('unterminated ' + name);
}
const names = ['openMainModal', 'openChatModal', 'openSideModal', 'openMainSideModal'];
const body = names
    .map(n =>
        method(n)
            .replace(/^(\s*)(\w+)\(([^)]*)\)/, (_m, ws, fn, args) => `${ws}${fn}(${args.replace(/:\s*\w+/g, '')})`)
            .replace(/new IfClose\(\)/g, "'IF_CLOSE'")
    )
    .join('\n');
const ModalState = { NONE: 0, MAIN: 1, CHAT: 2, SIDE: 4, TUT: 8 };
const ScriptState = { COUNTDIALOG: -1, PAUSEBUTTON: -2 };
const Stub = new Function('ModalState', 'ScriptState', `return class { modalState = 0; modalMain = -1; modalChat = -1; modalSide = -1; refreshModal = false; refreshModalClose = false; activeScript = null; resumeButtons = []; out = []; write(m) { this.out.push(m); } ${body} }`)(ModalState, ScriptState);

const setups: Record<string, (p: any) => void> = {
    nothing: () => {},
    main: p => p.openMainModal(10),
    chat: p => p.openChatModal(20),
    side: p => p.openSideModal(30),
    'main+side': p => p.openMainSideModal(10, 30),
    'chat then side': p => { p.openChatModal(20); p.openSideModal(30); }
};
const opens: Record<string, (p: any) => void> = {
    openMain: p => p.openMainModal(11),
    openChat: p => p.openChatModal(21),
    openSide: p => p.openSideModal(31),
    openMainSide: p => p.openMainSideModal(11, 31)
};
for (const [sname, setup] of Object.entries(setups)) {
    for (const [oname, open] of Object.entries(opens)) {
        const p = new Stub();
        setup(p);
        p.out = [];
        p.refreshModalClose = false;
        open(p);
        console.log(`${sname} | ${oname} | IF_CLOSE written inline: ${p.out.length} | refreshModalClose: ${p.refreshModalClose}`);
    }
}
