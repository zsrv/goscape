package world

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	gameclient "github.com/zsrv/goscape/pkg/io/protocol/game/client"
)

// The expected values in testdata/packetlimits/expected.json were produced by
// RUNNING Engine-TS: testdata/packetlimits/gen.ts cuts decodeIn() and read()
// out of src/engine/entity/NetworkPlayer.ts @e1dea19f as text, runs them under
// bun against the real ClientSocket, Packet, packet table, limits and
// decoders, and replaces only the handlers — each returns the next boolean of
// the scenario's script. The tests below replay the same packet streams
// through processIn / readPacket with the same scripted handler results.
//
//	bun run testdata/packetlimits/gen.ts <Engine-TS checkout> e1dea19f > testdata/packetlimits/expected.json
type packetLimitsFile struct {
	Pin    string `json:"pin"`
	Limits struct {
		Client     int `json:"client"`
		User       int `json:"user"`
		Restricted int `json:"restricted"`
	} `json:"limits"`
	Binds     int `json:"binds"`
	Synthetic struct {
		Op       int `json:"op"`
		Length   int `json:"length"`
		Category int `json:"category"`
	} `json:"synthetic"`
	Table []struct {
		Op       int    `json:"op"`
		Name     string `json:"name"`
		Length   int    `json:"length"`
		Decoder  bool   `json:"decoder"`
		Handler  bool   `json:"handler"`
		Category *int   `json:"category"`
	} `json:"table"`
	Scenarios []packetLimitsScenario `json:"scenarios"`
}

type packetLimitsScenario struct {
	Name    string `json:"name"`
	Packets []struct {
		Op      int    `json:"op"`
		Payload string `json:"payload"`
		Result  *bool  `json:"result"`
	} `json:"packets"`
	Tail  string `json:"tail"`
	Ticks []struct {
		Fed        int  `json:"fed"`
		User       int  `json:"user"`
		Client     int  `json:"client"`
		Restricted int  `json:"restricted"`
		Handled    int  `json:"handled"`
		Read       int  `json:"read"`
		Responded  bool `json:"responded"`
		Remaining  int  `json:"remaining"`
		Closed     bool `json:"closed"`
	} `json:"ticks"`
}

func loadPacketLimits(t *testing.T) packetLimitsFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "packetlimits", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f packetLimitsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Scenarios) == 0 || len(f.Table) == 0 {
		t.Fatal("expected.json has no scenarios or no packet table")
	}
	return f
}

// TestPacketLimitConstantsMatchTS: the three limits are the ones TS
// ClientGameProtCategory.ts declares.
func TestPacketLimitConstantsMatchTS(t *testing.T) {
	f := loadPacketLimits(t)
	if userEventLimit != f.Limits.User || clientEventLimit != f.Limits.Client || restrictedEventLimit != f.Limits.Restricted {
		t.Errorf("limits user/client/restricted: got %d/%d/%d, TS has %d/%d/%d",
			userEventLimit, clientEventLimit, restrictedEventLimit,
			f.Limits.User, f.Limits.Client, f.Limits.Restricted)
	}
}

// TestGameHandlersMatchTSDecoders pins which packets are counted at all. TS
// read() touches the counters only inside `if (decoder)`, so the set of
// packets with a gameHandlers entry must be exactly the set
// ClientGameProtRepository binds a decoder for — no more (NO_TIMEOUT had a
// no-op handler here and had to be special-cased out of the accounting), no
// fewer — and each must carry the category its TS message declares.
func TestGameHandlersMatchTSDecoders(t *testing.T) {
	f := loadPacketLimits(t)

	inTable := map[int]bool{}
	decoders := 0
	for _, row := range f.Table {
		inTable[row.Op] = true
		op := gameclient.Ops[row.Op]
		if op.Name == "" {
			t.Errorf("opcode %d (%s): in the TS packet table, unknown to gameclient.Ops", row.Op, row.Name)
			continue
		}
		if op.PayloadSize != row.Length {
			t.Errorf("opcode %d (%s): length %d, TS has %d", row.Op, row.Name, op.PayloadSize, row.Length)
		}
		if row.Decoder != row.Handler {
			t.Errorf("opcode %d (%s): TS binds a decoder without a handler (or the reverse); gameHandlers cannot express that", row.Op, row.Name)
		}
		if got := gameHandlers[row.Op] != nil; got != row.Decoder {
			t.Errorf("opcode %d (%s): gameHandlers entry present=%v, TS binds a decoder=%v", row.Op, row.Name, got, row.Decoder)
		}
		if row.Decoder {
			decoders++
			if row.Category == nil {
				t.Fatalf("opcode %d (%s): decoder without a category in expected.json", row.Op, row.Name)
			}
			if op.Category != *row.Category {
				t.Errorf("opcode %d (%s): category %d, the TS message has %d", row.Op, row.Name, op.Category, *row.Category)
			}
		}
	}
	if decoders != f.Binds {
		t.Errorf("decoders in the table: %d, bind lines in ClientGameProtRepository.ts: %d", decoders, f.Binds)
	}
	for opcode := range gameHandlers {
		if inTable[opcode] {
			continue
		}
		if gameclient.Ops[opcode].Name != "" {
			t.Errorf("opcode %d (%s): in gameclient.Ops, not in the TS packet table", opcode, gameclient.Ops[opcode].Name)
		}
		if gameHandlers[opcode] != nil {
			t.Errorf("opcode %d: has a handler, not in the TS packet table", opcode)
		}
	}
}

// TestProcessIn_PacketLimitsMatchTS replays every scenario of expected.json:
// the same packets, arriving in the same pieces before the same ticks, with
// every handler replaced by one that returns the scenario's next scripted
// boolean. After each tick the three counters, the number of handlers run,
// the bytes read, whether the read refreshed lastResponse, the bytes still
// buffered and whether the connection was closed must be what TS produced.
//
// Not parallel: it swaps the package-level gameHandlers and gameclient.Ops.
func TestProcessIn_PacketLimitsMatchTS(t *testing.T) {
	f := loadPacketLimits(t)

	var script []bool
	handled := 0
	stub := func(*Player, []byte) (bool, error) {
		if len(script) == 0 {
			t.Fatal("handler run with the scenario's script exhausted")
		}
		handled++
		result := script[0]
		script = script[1:]
		return result, nil
	}

	// Every handler becomes the stub, as in gen.ts.
	savedHandlers := gameHandlers
	t.Cleanup(func() { gameHandlers = savedHandlers })
	for opcode := range gameHandlers {
		if gameHandlers[opcode] != nil {
			gameHandlers[opcode] = stub
		}
	}

	// The synthetic packet gen.ts adds — a RESTRICTED_EVENT with a 2-byte
	// length on an opcode the table leaves free — so that those two arms of
	// read() are exercised the same way at every pin.
	synth := f.Synthetic.Op
	if gameclient.Ops[synth].Name != "" {
		t.Fatalf("opcode %d is %s; gen.ts must pick a free opcode for the synthetic packet", synth, gameclient.Ops[synth].Name)
	}
	gameclient.Ops[synth] = gameclient.Op{Name: "TEST_SYNTHETIC", PayloadSize: f.Synthetic.Length, Category: f.Synthetic.Category}
	gameHandlers[synth] = stub
	t.Cleanup(func() { gameclient.Ops[synth] = gameclient.Op{} })

	for _, sc := range f.Scenarios {
		t.Run(sc.Name, func(t *testing.T) {
			enc, dec := isaacPair([4]uint32{225, 8, 13, 21})
			p, _ := newTestPlayer(t)
			p.client.decryptor = dec
			s := newTestServer(t)
			p.client.server = s

			script = script[:0]
			var stream []byte
			for _, pkt := range sc.Packets {
				payload, err := hex.DecodeString(pkt.Payload)
				if err != nil {
					t.Fatal(err)
				}
				stream = append(stream, encryptOpcode(enc, byte(pkt.Op)))
				switch gameclient.Ops[pkt.Op].PayloadSize {
				case -1:
					stream = append(stream, byte(len(payload)))
				case -2:
					stream = append(stream, byte(len(payload)>>8), byte(len(payload)))
				}
				stream = append(stream, payload...)
				if pkt.Result != nil {
					script = append(script, *pkt.Result)
				}
			}
			// The tail is raw bytes that begin with an opcode.
			tail, err := hex.DecodeString(sc.Tail)
			if err != nil {
				t.Fatal(err)
			}
			if len(tail) > 0 {
				stream = append(stream, encryptOpcode(enc, tail[0]))
				stream = append(stream, tail[1:]...)
			}

			for tick, want := range sc.Ticks {
				if want.Fed > 0 {
					p.client.in.Write(stream[:want.Fed])
					stream = stream[want.Fed:]
				}
				handled = 0
				buffered := p.client.in.Len()
				s.cycleStats[statBandwidthIn] = 0
				p.lastResponse = -1

				p.processIn(tick)

				if p.userLimit != want.User || p.clientLimit != want.Client || p.restrictedLimit != want.Restricted {
					t.Errorf("tick %d: user/client/restricted = %d/%d/%d, TS %d/%d/%d",
						tick, p.userLimit, p.clientLimit, p.restrictedLimit, want.User, want.Client, want.Restricted)
				}
				if handled != want.Handled {
					t.Errorf("tick %d: handlers run = %d, TS %d", tick, handled, want.Handled)
				}
				if got := !p.client.connected(); got != want.Closed {
					t.Errorf("tick %d: connection closed = %v, TS %v", tick, got, want.Closed)
				}
				// TS counts `bytesStart - this.client.in.pos`, and adds it to
				// cycleStats[BANDWIDTH_IN] (NetworkPlayer.ts:79-81): the same
				// number, once from the buffer and once from the statistic.
				if got := buffered - p.client.in.Len(); got != want.Read {
					t.Errorf("tick %d: bytes read = %d, TS %d", tick, got, want.Read)
				}
				if got := int(s.cycleStats[statBandwidthIn]); got != want.Read {
					t.Errorf("tick %d: BANDWIDTH_IN = %d, TS read %d bytes", tick, got, want.Read)
				}
				if got := p.lastResponse == tick; got != want.Responded {
					t.Errorf("tick %d: lastResponse refreshed = %v, TS %v", tick, got, want.Responded)
				}
				if got := p.client.in.Len(); got != want.Remaining {
					t.Errorf("tick %d: bytes still buffered = %d, TS %d", tick, got, want.Remaining)
				}
			}
			if len(script) != 0 {
				t.Errorf("%d scripted handler results were never consumed", len(script))
			}
		})
	}
}

// TestProcessIn_ProtocolErrorStillFinishesTheTick: an op accepted earlier in
// the tick is acted on even though a later packet of the same tick closes the
// connection.
//
// TS read() answers an unknown opcode with `this.client.close(); return
// false;` (NetworkPlayer.ts:104-108 @e1dea19f). That false ends decodeIn's
// while loop and nothing more: decodeIn goes on to refresh lastResponse from
// the bytes read (:77-82) and returns true, and World.processClientsIn then
// runs its `userPath.length > 0 || opcalled` block (World.ts:613-625), which
// for an op from a player who is not busy clears moveClickRequest. goscape
// returned from processIn at the protocol error and skipped all of it.
//
// The bytes-read and lastResponse half is covered against the run reference
// by the two closing scenarios of TestProcessIn_PacketLimitsMatchTS; the
// moveClickRequest half is read off World.ts.
func TestProcessIn_ProtocolErrorStillFinishesTheTick(t *testing.T) {
	_, p, npc := makeOpNpcFixture(t)
	enc, dec := isaacPair([4]uint32{3, 1, 4, 1})
	p.client.decryptor = dec
	p.moveClickRequest = true
	p.lastResponse = -1

	var stream []byte
	stream = append(stream, encryptOpcode(enc, 194))
	stream = append(stream, p2Payload(npc.nid)...)
	stream = append(stream, encryptOpcode(enc, 3)) // not in this revision's table
	p.client.in.Write(stream)

	p.processIn(9)

	if p.client.connected() {
		t.Fatal("preflight: the unknown opcode did not close the connection")
	}
	if p.target != npc || !p.opcalled {
		t.Fatalf("preflight: the OPNPC1 before it was not accepted (target=%v opcalled=%v)", p.target, p.opcalled)
	}
	if p.userLimit != 1 {
		t.Errorf("userLimit: got %d, want 1", p.userLimit)
	}
	if p.moveClickRequest {
		t.Error("moveClickRequest: still true; TS World.ts:620-624 clears it for an op from a player who is not busy, protocol error later in the tick or not")
	}
	if p.lastResponse != 9 {
		t.Errorf("lastResponse: got %d, want 9 (bytes were read this tick)", p.lastResponse)
	}
	if got := p.client.in.Len(); got != 0 {
		t.Errorf("bytes still buffered: %d, want 0 (TS has taken the opcode byte it rejects)", got)
	}
}
