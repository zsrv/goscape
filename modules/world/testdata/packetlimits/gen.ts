// Generates the expected values for modules/world's packet-limit test by
// running Engine-TS's own NetworkPlayer.decodeIn() / read() over scripted
// packet streams.
//
//   bun run gen.ts <Engine-TS checkout> <pin> > expected.json
//
// What runs is the reference, not a transcription of it:
//
//   - decodeIn() and read() are cut out of src/engine/entity/NetworkPlayer.ts
//     as text (everything from `decodeIn() {` up to `encodeOut() {`) and
//     compiled into a class that has nothing else in it;
//   - the socket is the real src/server/ClientSocket.ts (buffer / read /
//     available), the buffer the real src/io/Packet.ts;
//   - the packet table is the real ClientGameProt.ts, the limits the real
//     ClientGameProtCategory.ts;
//   - every decoder ClientGameProtRepository.ts binds is the real one, built
//     with the arguments the bind line gives it, so each message carries the
//     category its model file declares.
//
// The one thing replaced is the handlers: each bound handler becomes a stub
// that returns the next boolean of the scenario's script. That is the point
// of the table — (packet category, handler result) -> which counter moves —
// and the real handlers need a whole World to run.
//
// One synthetic packet is added so that two arms of read() are reached at
// every revision: a RESTRICTED_EVENT message (the category exists and read()
// has an arm for it at every pin, but from 254 on no model file uses it) on a
// 2-byte-length packet (likewise: read() keeps the -2 arm and its 1600 cap).
// It takes the lowest opcode the pin's table leaves free.
//
// The same file runs against every pinned revision (274, 254, 245.2, 244,
// 225): packets that exist only at some pins are used where they exist.
//
// The checkout needs no node_modules and no tsconfig: the `#/` import alias
// is resolved here, and node-forge — which Packet.ts imports for RSA and
// nothing below touches — is stubbed.

import { plugin } from 'bun';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const [root, pin] = process.argv.slice(2);
if (!root || !pin) {
    console.error('usage: bun run gen.ts <Engine-TS checkout> <pin>');
    process.exit(2);
}
const src = join(root, 'src');

plugin({
    name: 'engine-ts',
    setup(build) {
        build.onResolve({ filter: /^#\// }, args => ({ path: join(src, args.path.slice(2).replace(/\.js$/, '.ts')) }));
        build.module('node-forge', () => ({ exports: { default: { pki: { rsa: {} }, jsbn: {} } }, loader: 'object' }));
    }
});

const client = join(src, 'network/game/client');
const Packet = (await import(join(src, 'io/Packet.ts'))).default;
const ClientSocket = (await import(join(src, 'server/ClientSocket.ts'))).default;
const ClientGameProt = (await import(join(client, 'ClientGameProt.ts'))).default;
const ClientGameProtCategory = (await import(join(client, 'ClientGameProtCategory.ts'))).default;
const ClientGameMessage = (await import(join(client, 'ClientGameMessage.ts'))).default;
const ClientGameMessageDecoder = (await import(join(client, 'ClientGameMessageDecoder.ts'))).default;

// ---- the repository: real decoders, scripted handlers ----

let script: boolean[] = [];
let handled = 0;
const stubHandler = {
    handle(): boolean {
        if (script.length === 0) {
            throw new Error('scenario script exhausted');
        }
        handled++;
        return script.shift()!;
    }
};

const decoders = new Map<number, any>();
const handlers = new Map<number, any>();
const ClientGameProtRepository = {
    getDecoder: (prot: any) => decoders.get(prot.id),
    getHandler: (prot: any) => handlers.get(prot.id)
};

const repoSrc = readFileSync(join(client, 'ClientGameProtRepository.ts'), 'utf8');
let binds = 0;
for (const line of repoSrc.split('\n')) {
    const text = line.trim();
    if (!text.startsWith('this.bind(')) {
        continue;
    }
    // this.bind(new XDecoder(<args>)?, new XHandler());
    const m = text.match(/^this\.bind\(new (\w+)(?:\(([^)]*)\))?(?:, new (\w+)\(\))?\);$/);
    if (!m) {
        throw new Error(`unparsed bind line: ${text}`);
    }
    const [, decoderName, argText, handlerName] = m;
    const Decoder = (await import(join(client, 'codec', `${decoderName}.ts`))).default;
    const args = (argText ?? '')
        .split(',')
        .map(a => a.trim())
        .filter(a => a.length > 0)
        .map(a => (a.startsWith('ClientGameProt.') ? ClientGameProt[a.slice('ClientGameProt.'.length)] : Number(a)));
    const decoder = new Decoder(...args);
    if (decoders.has(decoder.prot.id)) {
        throw new Error(`already defines ${decoder.prot.id}`);
    }
    decoders.set(decoder.prot.id, decoder);
    if (handlerName) {
        handlers.set(decoder.prot.id, stubHandler);
    }
    binds++;
}

// ---- synthetic packet: RESTRICTED_EVENT on a 2-byte length ----

let SYNTH_ID = 0;
while (ClientGameProt.byId[SYNTH_ID]) {
    SYNTH_ID++;
}
if (SYNTH_ID > 255) {
    throw new Error('no free opcode for the synthetic packet');
}
// (id, length) from 254 on; (index, id, length) before.
const SYNTH = ClientGameProt.length === 3 ? new ClientGameProt(255, SYNTH_ID, -2) : new ClientGameProt(SYNTH_ID, -2);
class SynthMessage extends ClientGameMessage {
    category = ClientGameProtCategory.RESTRICTED_EVENT;
}
class SynthDecoder extends ClientGameMessageDecoder {
    prot = SYNTH;
    decode() {
        return new SynthMessage();
    }
}
decoders.set(SYNTH_ID, new SynthDecoder());
handlers.set(SYNTH_ID, stubHandler);

// ---- decodeIn() / read(), lifted ----

const npSrc = readFileSync(join(src, 'engine/entity/NetworkPlayer.ts'), 'utf8');
const from = npSrc.indexOf('    decodeIn() {');
const to = npSrc.indexOf('    encodeOut() {');
if (from === -1 || to === -1 || to < from) {
    throw new Error('decodeIn()/read() not found in NetworkPlayer.ts');
}
const lifted = npSrc.slice(from, to);
if (!lifted.includes('read(): boolean {') || !lifted.includes('static inBuf')) {
    throw new Error('the lifted block is not decodeIn + inBuf + read');
}

const World = { currentTick: 0, cycleStats: [0] };
const WorldStat = { BANDWIDTH_IN: 0 };
(globalThis as any).__packetLimits = {
    World,
    WorldStat,
    ClientGameProtRepository,
    // NetworkPlayer.ts: `player instanceof NetworkPlayer && !(player.client
    // instanceof NullClientSocket)`. The harness never swaps the socket.
    isClientConnected: () => true
};

const dir = mkdtempSync(join(tmpdir(), 'packetlimits-'));
const liftedPath = join(dir, 'Lifted.ts');
writeFileSync(
    liftedPath,
    `import Packet from '#/io/Packet.js';
import ClientGameProt from '#/network/game/client/ClientGameProt.js';
import ClientGameProtCategory from '#/network/game/client/ClientGameProtCategory.js';
const { World, WorldStat, ClientGameProtRepository, isClientConnected } = (globalThis as any).__packetLimits;

export class NetworkPlayer {
    client: any;
    userLimit = 0;
    clientLimit = 0;
    restrictedLimit = 0;
    userPath: number[] = [];
    opcalled: boolean = false;
    lastConnected = -1;
    lastResponse = -1;

    constructor(client: any) {
        this.client = client;
    }

${lifted}}
`
);
const { NetworkPlayer } = await import(liftedPath);
rmSync(dir, { recursive: true });

class TestSocket extends ClientSocket {
    closed = false;
    send(): void {}
    close(): void {
        // TcpClientSocket.close: `this.state = -1; this.socket.end();`
        this.state = -1;
        this.closed = true;
    }
    terminate(): void {
        this.state = -1;
        this.closed = true;
    }
}

// ---- scenarios ----

type Pkt = { op: number; payload?: number[]; result?: boolean };

const P = ClientGameProt;
const zeros = (n: number): number[] => new Array(n).fill(0);
const rep = (n: number, f: (i: number) => Pkt): Pkt[] => Array.from({ length: n }, (_, i) => f(i));

// A packet with a decoder: `result` is what its handler will return.
const user = (result: boolean): Pkt => ({ op: P.CLOSE_MODAL.id, result });
const user6 = (result: boolean): Pkt => ({ op: P.OPLOC1.id, payload: [0x0c, 0x80, 0x0c, 0x80, 0x00, 0x07], result });
const move = (result: boolean): Pkt => ({ op: P.MOVE_GAMECLICK.id, payload: [0, 0x0c, 0x80, 0x0c, 0x80, 1, 255], result });
const clientEv = (result: boolean): Pkt => ({ op: P.IDLE_TIMER.id, result });
const restricted = (result: boolean): Pkt => ({ op: SYNTH_ID, payload: [9, 9, 9, 9], result });
// Packets in the table with no decoder: read and dropped.
const noTimeout = (): Pkt => ({ op: P.NO_TIMEOUT.id });
const anticheat = (): Pkt => ({ op: P.ANTICHEAT_OPLOGIC1.id, payload: zeros(P.ANTICHEAT_OPLOGIC1.length) });
const anticheatVar = (): Pkt => ({ op: P.ANTICHEAT_CYCLELOGIC2.id, payload: [7, 7] });
for (const prot of [P.NO_TIMEOUT, P.ANTICHEAT_OPLOGIC1, P.ANTICHEAT_CYCLELOGIC2]) {
    if (decoders.has(prot.id) || (prot === P.ANTICHEAT_CYCLELOGIC2 && prot.length !== -1)) {
        throw new Error(`packet ${prot.id} is not the decoder-less packet the scenarios take it for at this pin`);
    }
}
// Packets only some pins have (undefined where the pin lacks them).
const mouseMove = P.EVENT_MOUSE_MOVE; // 254+: CLIENT_EVENT, 1-byte length
const eventTracking = P.EVENT_TRACKING && decoders.has(P.EVENT_TRACKING.id) ? P.EVENT_TRACKING : undefined; // up to 245.2: RESTRICTED_EVENT, 2-byte length
const mapBuilt = P.MAP_BUILD_COMPLETE; // 254+: no decoder
const rebuildGetMaps = P.REBUILD_GETMAPS; // 225: RESTRICTED_EVENT, 1-byte length

// An opcode that is in nobody's table (the synthetic packet has taken the
// lowest free one).
let UNKNOWN_ID = SYNTH_ID + 1;
while (ClientGameProt.byId[UNKNOWN_ID]) {
    UNKNOWN_ID++;
}

type Scenario = {
    name: string;
    packets: Pkt[];
    // Bytes that arrive before each tick; the rest arrive before the tick
    // after the last entry. Omitted: everything is there before tick 0.
    feed?: number[];
    // Raw bytes appended after the packets (an unknown opcode, an oversized
    // length).
    tail?: number[];
};

const scenarios: Scenario[] = [
    { name: 'user packets, handler true: 5 a tick', packets: rep(12, () => user(true)) },
    { name: 'user packets, handler false: charged to the client limit, 20 a tick', packets: rep(45, () => user(false)) },
    { name: 'user packets, alternating true/false', packets: rep(14, i => user(i % 2 === 0)) },
    { name: 'user packets, alternating false/true', packets: rep(14, i => user(i % 2 === 1)) },
    { name: 'user packets with a payload, false then true', packets: [...rep(19, () => user6(false)), ...rep(7, () => user6(true))] },
    { name: 'user packets, variable length, true/false/false', packets: rep(30, i => move(i % 3 === 0)) },
    { name: 'four true, then nineteen false, then true', packets: [...rep(4, () => user(true)), ...rep(19, () => user(false)), ...rep(3, () => user(true))] },
    { name: 'nineteen false, one true, one false, one true', packets: [...rep(19, () => user(false)), user(true), user(false), user(true)] },
    { name: 'client packets, handler true: 20 a tick', packets: rep(45, () => clientEv(true)) },
    { name: 'client packets, handler false: still the client limit', packets: rep(45, () => clientEv(false)) },
    ...(mouseMove && decoders.has(mouseMove.id) ? [{ name: 'client packets, variable length', packets: rep(23, (i): Pkt => ({ op: mouseMove.id, payload: [1, 2, 3], result: i % 2 === 0 })) }] : []),
    ...(eventTracking ? [{ name: 'EVENT_TRACKING is restricted: 2 a tick, true or false', packets: rep(5, (i): Pkt => ({ op: eventTracking.id, payload: [1, 2, 3], result: i % 2 === 0 })) }] : []),
    ...(rebuildGetMaps ? [{ name: 'REBUILD_GETMAPS is restricted: 2 a tick, true or false', packets: rep(5, (i): Pkt => ({ op: rebuildGetMaps.id, payload: [0, 50, 50], result: i % 2 === 1 })) }] : []),
    { name: 'restricted packets, handler true: 2 a tick', packets: rep(5, () => restricted(true)) },
    { name: 'restricted packets, handler false: still the restricted limit', packets: rep(5, () => restricted(false)) },
    { name: 'packets with no decoder count against nothing', packets: [...rep(40, () => noTimeout()), ...rep(30, () => anticheat()), ...rep(30, () => anticheatVar()), ...(mapBuilt && !decoders.has(mapBuilt.id) ? rep(30, (): Pkt => ({ op: mapBuilt.id })) : [])] },
    { name: 'no-decoder packets between user packets', packets: [...rep(4, () => user(true)), ...rep(40, () => noTimeout()), user(true), ...rep(10, () => noTimeout()), user(true)] },
    { name: 'the user limit stops client packets too', packets: [...rep(5, () => user(true)), ...rep(3, () => clientEv(true)), user(true)] },
    { name: 'the client limit stops user packets too', packets: [...rep(20, () => clientEv(true)), ...rep(3, () => user(true))] },
    { name: 'the restricted limit stops everything', packets: [restricted(true), user(true), restricted(false), user(true), clientEv(true), restricted(true)] },
    { name: 'a mix under every limit is read in one tick', packets: [...rep(4, () => user(true)), ...rep(15, () => user(false)), ...rep(4, () => clientEv(true)), restricted(true), ...rep(8, () => noTimeout())] },
    { name: 'a limit reached on the last packet', packets: rep(5, () => user(true)) },
    { name: 'a packet whose payload arrives a tick late', packets: [user(true), user6(true), user(false)], feed: [3] },
    { name: 'a packet whose opcode arrives alone (fixed length)', packets: [user6(false), user(true)], feed: [1] },
    { name: 'a variable-length packet split after its length byte', packets: [move(true), user(true)], feed: [2, 4] },
    { name: 'an unknown opcode closes the connection', packets: [user(true), user(false)], tail: [UNKNOWN_ID, 0, 0] },
    { name: 'an oversized 2-byte length closes the connection', packets: [user(true)], tail: [SYNTH_ID, 0x06, 0x41, 0, 0] },
    { name: 'a 2-byte length of exactly 1600 is read', packets: [{ op: SYNTH_ID, payload: zeros(1600), result: true }, user(true)] }
];

function encode(pkt: Pkt): number[] {
    const prot = ClientGameProt.byId[pkt.op];
    const payload = pkt.payload ?? [];
    if (prot.length === -1) {
        return [pkt.op, payload.length, ...payload];
    } else if (prot.length === -2) {
        return [pkt.op, payload.length >> 8, payload.length & 0xff, ...payload];
    }
    if (payload.length !== prot.length) {
        throw new Error(`packet ${pkt.op}: payload ${payload.length}, table says ${prot.length}`);
    }
    return [pkt.op, ...payload];
}

const out: any[] = [];
for (const sc of scenarios) {
    const bytes = [...sc.packets.flatMap(encode), ...(sc.tail ?? [])];
    script = sc.packets.filter(p => p.result !== undefined).map(p => p.result!);

    const socket = new TestSocket();
    const player = new NetworkPlayer(socket);

    const ticks: any[] = [];
    let fed = 0;
    for (let tick = 0; tick < 40; tick++) {
        const feed = sc.feed ?? [];
        const n = tick < feed.length ? feed[tick] : bytes.length - fed;
        if (n > 0) {
            socket.buffer(Buffer.from(bytes.slice(fed, fed + n)));
            fed += n;
        }

        World.currentTick = tick;
        World.cycleStats[0] = 0;
        handled = 0;
        const lastResponse = player.lastResponse;
        player.decodeIn();
        ticks.push({
            fed: n,
            user: player.userLimit,
            client: player.clientLimit,
            restricted: player.restrictedLimit,
            handled,
            read: World.cycleStats[0],
            responded: player.lastResponse !== lastResponse,
            remaining: socket.available,
            closed: socket.closed
        });

        if (socket.closed || (fed === bytes.length && socket.available === 0)) {
            break;
        }
    }
    if (!socket.closed && (socket.available !== 0 || script.length !== 0)) {
        throw new Error(`scenario "${sc.name}" did not drain`);
    }

    out.push({
        name: sc.name,
        packets: sc.packets.map(p => ({ op: p.op, payload: Buffer.from(p.payload ?? []).toString('hex'), ...(p.result === undefined ? {} : { result: p.result }) })),
        tail: Buffer.from(sc.tail ?? []).toString('hex'),
        ticks
    });
}

// The packets read() counts: every one the repository binds a decoder for,
// with the category its decoded message carries.
const table: any[] = [];
for (const prot of ClientGameProt.byId) {
    if (!prot || prot.id === SYNTH_ID) {
        continue;
    }
    const decoder = decoders.get(prot.id);
    const name = Object.keys(ClientGameProt).find(k => (ClientGameProt as any)[k] === prot);
    const row: any = { op: prot.id, name, length: prot.length, decoder: decoder !== undefined, handler: handlers.has(prot.id) };
    if (decoder) {
        const buf = Packet.alloc(1);
        buf.pos = 0;
        buf.data.fill(0, 0, 64);
        row.category = decoder.decode(buf, prot.length < 0 ? 16 : prot.length).category.id;
    }
    table.push(row);
}

process.stdout.write(
    JSON.stringify(
        {
            pin,
            source: 'src/engine/entity/NetworkPlayer.ts decodeIn()/read(), run under bun by gen.ts',
            limits: {
                client: ClientGameProtCategory.CLIENT_EVENT.limit,
                user: ClientGameProtCategory.USER_EVENT.limit,
                restricted: ClientGameProtCategory.RESTRICTED_EVENT.limit
            },
            binds,
            synthetic: { op: SYNTH_ID, length: -2, category: ClientGameProtCategory.RESTRICTED_EVENT.id },
            table,
            scenarios: out
        },
        null,
        1
    ) + '\n'
);
