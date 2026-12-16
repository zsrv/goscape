// bun run gen/all.mts <output directory> [suite,suite,...]
import { init, writeSites } from './harness.mts';
import * as pure from './pure.mts';
import { coreOps } from './core.mts';
import { serverOps } from './server.mts';
import { playerOps } from './player.mts';
import { npcOps, locOps } from './npcloc.mts';
import { objInvOps } from './objinv.mts';
import { runnerOps } from './runner.mts';

const dir = process.argv[2];
const only = process.argv[3];
if (!dir) throw new Error('usage: all.mts <output directory> [suites]');
init();
const suites: Record<string, (d: string) => void> = {
    number: pure.numberOps,
    string: pure.stringOps,
    debug: pure.debugOps,
    enum: pure.enumOps,
    config: pure.configOps,
    db: pure.dbOps,
    core: coreOps,
    server: serverOps,
    player: playerOps,
    npc: npcOps,
    loc: locOps,
    objinv: objInvOps,
    runner: runnerOps
};
for (const [name, fn] of Object.entries(suites)) {
    if (!only || only.split(',').includes(name)) fn(dir);
}
// the coverage of the reference's throw sites needs every suite's calls
if (!only) writeSites(dir, 'ts245_throw_sites.txt');
process.exit(0);
