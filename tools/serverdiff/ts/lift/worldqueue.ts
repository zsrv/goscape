// The world-queue loop of World.processWorld (World.ts:548-573 @aade159f),
// lifted onto the reference's own LinkList and WorldQueueRequest, to learn on
// which ticks a self-requeueing world script runs.
import LinkList from '#/datastruct/LinkList.js';
import * as WorldQueue from '#/engine/WorldQueue.js';

const WORLD_SUSPENDED = 6;
const FINISHED = 1;
const Request = Object.values(WorldQueue)[0] as any;

type Fake = { name: string; rounds: number; delayArg: number; fired: number[] };

function run(label: string, setup: (enqueue: (s: Fake, delay: number) => void) => Fake[], ticks: number) {
    const queue = new LinkList<any>();
    let currentTick = 0;
    // World.enqueueScript (World.ts:1307-1309)
    const enqueue = (s: Fake, delay: number = 0) => queue.addTail(new Request(s, currentTick + delay + 1));
    const scripts = setup(enqueue);
    for (currentTick = 1; currentTick <= ticks; currentTick++) {
        for (const request of queue.all()) {
            if (currentTick < request.executionTick) {
                continue;
            }
            const script = request.script as Fake;
            // ScriptRunner.execute: one more round, suspends to the world until done
            script.fired.push(currentTick);
            script.rounds--;
            const state = script.rounds > 0 ? WORLD_SUSPENDED : FINISHED;
            request.unlink();
            if (state === WORLD_SUSPENDED) {
                enqueue(script, script.delayArg);
            }
        }
    }
    console.log(label + ': ' + scripts.map(s => `${s.name}=[${s.fired.join(',')}]`).join(' '));
}

const mk = (name: string, rounds: number, delayArg = 0): Fake => ({ name, rounds, delayArg, fired: [] });

run('alone', enq => { const a = mk('A', 5); enq(a, 0); return [a]; }, 12);
run('two', enq => { const a = mk('A', 5); const b = mk('B', 5); enq(a, 0); enq(b, 0); return [a, b]; }, 14);
run('first-short', enq => { const a = mk('A', 6); const b = mk('B', 2); enq(a, 0); enq(b, 0); return [a, b]; }, 14);
run('behind-a-sleeper', enq => { const a = mk('A', 5); const z = mk('Z', 1); enq(a, 0); enq(z, 6); return [a, z]; }, 14);
run('delay1-alone', enq => { const a = mk('A', 4, 1); enq(a, 1); return [a]; }, 14);
