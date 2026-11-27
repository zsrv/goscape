// The world-queue loop of World.processWorld (World.ts:562-588 @3c16994c),
// lifted onto the reference's own LinkList and EntityQueueState, to learn on
// which passes a self-requeueing world script fires.
import LinkList from '#/util/LinkList.js';
import { EntityQueueState } from '#/engine/entity/PlayerQueueRequest.js';

const WORLD_SUSPENDED = 6;
const FINISHED = 1;

type Fake = { name: string; rounds: number; delayArg: number; fired: number[] };

function run(label: string, setup: (enqueue: (s: Fake, delay: number) => void) => Fake[], passes: number) {
    const queue = new LinkList<EntityQueueState>();
    // World.enqueueScript (World.ts:1275-1277)
    const enqueue = (s: Fake, delay: number = 0) => queue.addTail(new EntityQueueState(s as any, delay + 1));
    const scripts = setup(enqueue);
    for (let pass = 1; pass <= passes; pass++) {
        for (let request: EntityQueueState | null = queue.head(); request; request = queue.next()) {
            const delay = request.delay--;
            if (delay > 0) {
                continue;
            }
            const script = request.script as unknown as Fake;
            // ScriptRunner.execute: one more round, suspends to the world until done
            script.fired.push(pass);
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
