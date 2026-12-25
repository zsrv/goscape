// node --import tsx gen/all.mts <output directory> [suite,suite,...]
import { report } from './sites.mts'; // first: it watches every Error made
import { init } from './harness.mts';
import * as pure from './pure.mts';
import { coreOps } from './core.mts';
import { serverOps } from './server.mts';
import { playerOps } from './player.mts';
import { npcOps, locOps } from './npcloc.mts';
import { objInvOps } from './objinv.mts';
import { aiQueue } from './aiqueue.mts';
import { miscErrors } from './misc.mts';
import { runnerErrors } from './runner.mts';

const dir = process.argv[2];
const only = process.argv[3];
if (!dir) throw new Error('usage: all.mts <output directory> [suites]');
init();
const suites: Record<string, (d: string) => void> = {
    number: pure.numberOps,
    string: pure.stringOps,
    debug: pure.debugOps,
    enum: pure.enumOps,
    struct: pure.structOps,
    config: pure.configOps,
    db: pure.dbOps,
    core: coreOps,
    server: serverOps,
    player: playerOps,
    npc: npcOps,
    loc: locOps,
    objinv: objInvOps,
    misc: miscErrors,
    aiqueue: aiQueue,
    runner: runnerErrors
};
for (const [name, fn] of Object.entries(suites)) {
    if (!only || only.split(',').includes(name)) fn(dir);
}
if (!only) report(dir);
process.exit(0);
