// Generates the expected values for player_loop_test.go by running the
// player loop of Engine-TS at this branch's pin: the HashTable and Linkable
// classes themselves, and the statements of World.processLogins that derive
// a player's key from the client address.
//
//   bun run gen.ts <Engine-TS checkout>/src <pin> > expected.json
//
// HashTable.ts and Linkable.ts are read from the checkout and evaluated.
// World.ts cannot be loaded on its own (it starts the whole engine), so the
// key derivation is cut out of its source text — from
// `const remote = player.client.remoteAddress;` to the 127.0.0.1 add in the
// else arm (World.ts:902-916 @2e3bcf43) — and evaluated as it stands, inside
// the `if (isClientConnected(player)) {` it belongs to.
//
// A scenario is a list of steps. After every step the generator records
//
//   order   what `playerLoop.all()` yields: the order every per-tick pass
//           visits the players in;
//   linked  the players actually chained into the buckets, bucket by bucket,
//           read straight off the next pointers.
//
// The two are the same list unless a player's key is 0. HashTable.all()
// stops a bucket at the first node whose key is 0n (that is how it
// recognises the sentinel), so a player with key 0 and every player behind
// it in bucket 0 are linked but never yielded. goscape does not reproduce
// that; the Go test compares its order with `linked` and requires `order`
// to agree in every scenario not marked `hidden`.
//
// `addresses` lists what the key derivation makes of single addresses,
// including the ones for which TS does not add the player at all.

import { readFileSync } from 'node:fs';
import { join } from 'node:path';

const [srcDir, pin] = process.argv.slice(2);
if (!srcDir || !pin) {
    console.error('usage: bun run gen.ts <Engine-TS checkout>/src <pin>');
    process.exit(2);
}

// The two classes are evaluated from their source files rather than
// imported: HashTable.ts imports Linkable through the checkout's `#/` path
// alias, which only resolves with the checkout's own tsconfig in reach.
// Nothing but the import line and the `export default` keywords is removed.
function classSource(file: string): string {
    return readFileSync(join(srcDir, file), 'utf8')
        .replace(/^import .*$/gm, '')
        .replace(/^export default /gm, '');
}
const containerJs = new Bun.Transpiler({ loader: 'ts' }).transformSync(classSource('datastruct/Linkable.ts') + classSource('datastruct/HashTable.ts'));
const { HashTable, Linkable } = new Function(`${containerJs}\nreturn { HashTable, Linkable };`)();

const worldSrc = readFileSync(join(srcDir, 'engine/World.ts'), 'utf8');
const declaration = /readonly playerLoop: HashTable<Player> = new HashTable\((\d+)\);/.exec(worldSrc);
if (!declaration) {
    throw new Error('World.ts: playerLoop declaration not found');
}
const bucketCount = parseInt(declaration[1]);

const blockStart = worldSrc.indexOf('const remote = player.client.remoteAddress;');
const blockEndMarker = 'this.playerLoop.add(2130706433n, player);';
const blockEnd = worldSrc.indexOf(blockEndMarker, blockStart);
if (blockStart < 0 || blockEnd < 0) {
    throw new Error('World.ts: key derivation not found');
}
const keyDerivation = worldSrc.slice(blockStart, blockEnd + blockEndMarker.length);
// `this` is the world; the block reads this.playerLoop only.
const addToLoop = new Function('player', 'isClientConnected', `if (isClientConnected(player)) {\n${keyDerivation}\n}`);

class Player extends Linkable {
    constructor(
        readonly name: string,
        readonly client: { remoteAddress: string } | null
    ) {
        super();
    }
}

// A player without a socket stands for TS's `!isClientConnected(player)`.
const isClientConnected = (player: Player) => player.client !== null;

type Step = { op: 'login'; name: string; addr: string | null } | { op: 'logout'; name: string } | { op: 'pass'; logout: string[] };

interface Scenario {
    name: string;
    steps: Step[];
}

const scenarios: Scenario[] = [
    {
        name: 'mixed addresses',
        steps: [
            { op: 'login', name: 'ann', addr: '10.0.0.7' },
            { op: 'login', name: 'bob', addr: '192.168.1.2' },
            { op: 'login', name: 'cat', addr: '10.0.0.7' }, // the same address as ann
            { op: 'login', name: 'dan', addr: '2001:db8:a1::1' },
            { op: 'login', name: 'eve', addr: null }, // headless
            { op: 'login', name: 'fay', addr: '203.0.113.16' },
            { op: 'login', name: 'gus', addr: '::1' },
            { op: 'login', name: 'hal', addr: '::ffff:10.1.2.5' },
            { op: 'login', name: 'ivy', addr: '255.255.255.255' },
            { op: 'login', name: 'jon', addr: 'fe80::3%eth0' },
            { op: 'login', name: 'kim', addr: '2001:db8:1234:5678::9' },
            { op: 'login', name: 'lee', addr: '192.168.1.2' } // the same address as bob
        ]
    },
    {
        name: 'bucket order is the reverse of login order',
        steps: [
            { op: 'login', name: 'first', addr: '10.0.0.7' },
            { op: 'login', name: 'second', addr: '10.0.0.2' }
        ]
    },
    {
        name: 'login, logout, login',
        steps: [
            { op: 'login', name: 'ann', addr: '10.0.0.1' },
            { op: 'login', name: 'bob', addr: '10.0.0.9' },
            { op: 'login', name: 'cat', addr: '10.0.0.17' },
            { op: 'login', name: 'dan', addr: '10.0.0.4' },
            { op: 'logout', name: 'ann' },
            { op: 'login', name: 'ann', addr: '10.0.0.1' }, // back from the same address: now last in its bucket
            { op: 'logout', name: 'cat' },
            { op: 'login', name: 'cat', addr: '10.0.0.3' }, // back from another address: another bucket
            { op: 'logout', name: 'dan' },
            { op: 'logout', name: 'bob' },
            { op: 'login', name: 'bob', addr: null },
            { op: 'logout', name: 'ann' },
            { op: 'logout', name: 'cat' },
            { op: 'logout', name: 'bob' }
        ]
    },
    {
        name: 'logouts during a pass',
        steps: [
            { op: 'login', name: 'ann', addr: '10.0.0.1' },
            { op: 'login', name: 'bob', addr: '10.0.0.9' },
            { op: 'login', name: 'cat', addr: '10.0.0.17' },
            { op: 'login', name: 'dan', addr: '10.0.0.4' },
            { op: 'login', name: 'eve', addr: '10.0.0.12' },
            { op: 'login', name: 'fay', addr: '10.0.0.6' },
            // processLogouts: the player being visited is the one removed.
            { op: 'pass', logout: ['bob', 'dan', 'fay'] },
            { op: 'pass', logout: ['ann', 'cat', 'eve'] },
            { op: 'pass', logout: [] }
        ]
    },
    {
        name: 'key 0',
        steps: [
            { op: 'login', name: 'bea', addr: '10.0.0.16' },
            { op: 'login', name: 'zed', addr: '2001:db8:100::1' }, // 0x100 % 256 = 0
            { op: 'login', name: 'amy', addr: '10.0.0.8' },
            { op: 'login', name: 'col', addr: '10.0.0.9' },
            { op: 'logout', name: 'zed' }
        ]
    }
];

const addresses = [
    '10.0.0.7',
    '127.0.0.1',
    '203.0.113.47',
    '255.255.255.255',
    '10.0.0.0',
    '0.0.0.0',
    '::ffff:127.0.0.1',
    '::ffff:10.0.0.0',
    '1.2.3',
    '1.2.3.4.5',
    '1.2.3.4:5678',
    '0x10.1.1.1',
    '300.1.1.1',
    '4294967296.0.0.9',
    ' 10.0.0.7',
    '::1',
    '2001:db8:a1::1',
    '2001:db8:1234:5678::9',
    '2001:db8:0:1::5',
    '2001:db8:100::1',
    '2001:db8:ffff::1',
    '2001:db8::1',
    'fe80::1',
    'fe80::3%eth0',
    '::',
    '1:2',
    '1:2:-7::',
    '1:2:0x1f::',
    '1:2:1g::',
    'unknown',
    'pipe',
    ''
];

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Table = any;

function order(table: Table): string[] {
    const names: string[] = [];
    for (const player of table.all()) {
        names.push((player as Player).name);
    }
    return names;
}

function linked(table: Table): string[] {
    const names: string[] = [];
    for (const sentinel of table.buckets) {
        for (let node = sentinel.next; node !== sentinel; node = node.next) {
            names.push((node as Player).name);
        }
    }
    return names;
}

function login(table: Table, player: Player) {
    try {
        addToLoop.call({ playerLoop: table }, player, isClientConnected);
    } catch (err) {
        return { outcome: 'throws', error: (err as Error).name };
    }
    if (player.prev === null) {
        return { outcome: 'not added' };
    }
    return { outcome: 'added', key: player.key.toString(), bucket: Number(player.key & BigInt(table.bucketCount - 1)) };
}

const out = {
    pin,
    bucketCount,
    scenarios: scenarios.map(scenario => {
        const table = new HashTable(bucketCount);
        const players = new Map<string, Player>();
        let hidden = false;
        const steps = scenario.steps.map(step => {
            const record: Record<string, unknown> = { ...step };
            if (step.op === 'login') {
                const player = new Player(step.name, step.addr === null ? null : { remoteAddress: step.addr });
                players.set(step.name, player);
                Object.assign(record, login(table, player));
            } else if (step.op === 'logout') {
                players.get(step.name)!.unlink(); // World.removePlayer: `player.unlink();`
            } else {
                const visited: string[] = [];
                for (const player of table.all()) {
                    visited.push((player as Player).name);
                    if (step.logout.includes((player as Player).name)) {
                        player.unlink();
                    }
                }
                record.visited = visited;
            }
            record.order = order(table);
            record.linked = linked(table);
            hidden ||= (record.order as string[]).join() !== (record.linked as string[]).join();
            return record;
        });
        return { name: scenario.name, hidden, steps };
    }),
    addresses: addresses.map(addr => ({ addr, ...login(new HashTable(bucketCount), new Player('x', { remoteAddress: addr })) })),
    headless: login(new HashTable(bucketCount), new Player('x', null))
};

console.log(JSON.stringify(out, null, 1));
