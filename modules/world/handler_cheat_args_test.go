package world

import (
	"bytes"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/zone"
)

// TestSplitCheatMatchesTS: cmd, args and two tryParseInt results for inputs a
// player can type. The expected values were produced by RUNNING the first
// lines of ClientCheatHandler.handle (ClientCheatHandler.ts:47-50 @1d25566c)
// and the pinned util/TryParse.ts under bun:
//
//	const args = cheat.toLowerCase().split(' ');
//	const cmd = args.shift();
//	rejected = cmd === undefined || cmd.length <= 0;
//	int0 = tryParseInt(args[0], -7); int1 = tryParseInt(args[1], -7);
func TestSplitCheatMatchesTS(t *testing.T) {
	for _, tc := range []struct {
		cheat      string
		cmd        string
		args       []string
		rejected   bool
		int0, int1 int
	}{
		{"speed", "speed", []string{}, false, -7, -7},
		{"speed ", "speed", []string{""}, false, -7, -7},
		{"speed 600", "speed", []string{"600"}, false, 600, -7},
		{"speed  600", "speed", []string{"", "600"}, false, -7, 600},
		{"speed\t600", "speed\t600", []string{}, false, -7, -7},
		{"Speed 0x40", "speed", []string{"0x40"}, false, 64, -7},
		{"getvar foo bar", "getvar", []string{"foo", "bar"}, false, -7, -7},
		{"locadd  ", "locadd", []string{"", ""}, false, -7, -7},
		{"ban  60", "ban", []string{"", "60"}, false, -7, 60},
		{"ban bob", "ban", []string{"bob"}, false, -7, -7},
		{"ban bob ", "ban", []string{"bob", ""}, false, -7, -7},
		{"kick ", "kick", []string{""}, false, -7, -7},
		{"slowreboot ", "slowreboot", []string{""}, false, -7, -7},
		{"setvar foo  5", "setvar", []string{"foo", "", "5"}, false, -7, -7},
		{"give  whip", "give", []string{"", "whip"}, false, -7, -7},
		{"give whip 5abc", "give", []string{"whip", "5abc"}, false, -7, 5},
		{"tele 0,50,50 junk", "tele", []string{"0,50,50", "junk"}, false, 0, -7},
		{" tele", "", []string{"tele"}, true, -7, -7},
		{"", "", []string{}, true, -7, -7},
		{"a  b   c", "a", []string{"", "b", "", "", "c"}, false, -7, -7},
	} {
		cmd, args := splitCheat(tc.cheat)
		if cmd != tc.cmd || !slices.Equal(args, tc.args) {
			t.Errorf("splitCheat(%q) = %q, %q; TS %q, %q", tc.cheat, cmd, args, tc.cmd, tc.args)
		}
		if got := cmd == ""; got != tc.rejected {
			t.Errorf("splitCheat(%q): empty command = %v, TS rejects = %v", tc.cheat, got, tc.rejected)
		}
		if got0, got1 := cheatArgInt(args, 0, -7), cheatArgInt(args, 1, -7); got0 != tc.int0 || got1 != tc.int1 {
			t.Errorf("tryParseInt of args[0], args[1] of %q: got %d, %d; TS %d, %d", tc.cheat, got0, got1, tc.int0, tc.int1)
		}
	}
}

// cheatOutput runs one cheat and returns what the handler reported and
// everything it wrote to the player.
func cheatOutput(t *testing.T, p *Player, cc net.Conn, cheat string) (bool, []byte) {
	t.Helper()
	pkt := packet.NewPacket(nil)
	pkt.PJStrLF(cheat)
	handled, err := handleClientCheat(p, pkt.Data)
	if err != nil {
		t.Fatalf("handleClientCheat(%q): %v", cheat, err)
	}
	return handled, drainAfterTele(t, p, cc)
}

// The tests below pin commands whose outcome changed when the handler took
// TS's argument array. In each, the usage check is `args.length < N` on that
// array and nothing else (line cited per case); expectations are read off
// ClientCheatHandler.ts @1d25566c.

// TS :155-167. `::speed ` — a trailing space — has ONE argument, the empty
// string: args.length < 1 is false, tryParseInt(”, 20) is 20, and the world
// speed becomes 20ms. goscape treated it as no argument (usage, false).
func TestClientCheat_SpeedTrailingSpaceIsAnEmptyArgument(t *testing.T) {
	p, cc, s := teleTestPlayer(t)
	p.staffModLevel = 4
	s.tickRate = 600 * time.Millisecond

	handled, out := cheatOutput(t, p, cc, "speed ")
	if !handled {
		t.Error("handled: got false, want true (TS :686)")
	}
	if s.tickRate != 20*time.Millisecond {
		t.Errorf("tickRate: got %v, want 20ms", s.tickRate)
	}
	if !bytes.Contains(out, []byte("World speed was changed to 20ms")) {
		t.Errorf("missing 'World speed was changed to 20ms'; wrote %q", out)
	}

	// No argument at all is still the usage error.
	handled, out = cheatOutput(t, p, cc, "speed")
	if handled || !bytes.Contains(out, []byte("Usage: ::speed <ms>")) {
		t.Errorf("::speed: handled=%v, wrote %q; want false and the usage line (TS :156-157)", handled, out)
	}
}

// TS :493-502, :505-514, :516-526, :529-539. Two spaces after the command
// make args [”, ”] — the name is ”, no such config, `return false`.
// goscape took strings.Fields(...)[0] of a tail holding only a space and
// indexed an empty slice: the panic was recovered by the tick, which logged
// the admin out.
func TestClientCheat_BlankNameIsRefusedNotAPanic(t *testing.T) {
	for _, cmd := range []string{"locadd", "npcadd", "openmain", "openoverlay"} {
		p, cc, _ := teleTestPlayer(t)
		p.staffModLevel = 3
		if handled, _ := cheatOutput(t, p, cc, cmd+"  "); handled {
			t.Errorf("::%s followed by two spaces: handled = true, want false", cmd)
		}
		if handled, _ := cheatOutput(t, p, cc, cmd+" "); handled {
			t.Errorf("::%s followed by one space: handled = true, want false", cmd)
		}
	}
}

// TS :281-318. The variable is args[0]; anything after it is ignored.
// goscape looked up the whole rest of the line ("foo bar"), found nothing
// and returned false without a reply.
func TestClientCheat_GetvarReadsTheFirstArgumentOnly(t *testing.T) {
	p, cc, _ := setvarTestFixture(t)
	p.varps[0] = 42

	handled, out := cheatOutput(t, p, cc, "getvar transmit_only and more")
	if !handled {
		t.Error("handled: got false, want true (TS :686)")
	}
	if want := "get transmit_only: 42"; !bytes.Contains(out, []byte(want)) {
		t.Errorf("missing %q; wrote %q", want, out)
	}
}

// TS :638-648 and :651-661. `args.length < 2` is the whole check. Two spaces
// after the command give args [”, '60']: length 2, so the ban (mute) goes
// out for the empty username and the staff member is told so. goscape added
// its own "username is empty" test and answered with the usage line.
func TestClientCheat_BanAndMuteTakeAnEmptyUsername(t *testing.T) {
	for _, cmd := range []string{"ban", "mute"} {
		p, cc, _, rec := supermodSetup(t)

		handled, out := cheatOutput(t, p, cc, cmd+"  60")
		if !handled {
			t.Errorf("::%s with an empty username: handled = false, want true (TS :686)", cmd)
		}
		verb := map[string]string{"ban": "banned", "mute": "muted"}[cmd]
		if want := fmt.Sprintf("Player '' has been %s for 60 minutes.", verb); !bytes.Contains(out, []byte(want)) {
			t.Errorf("::%s: missing %q; wrote %q", cmd, want, out)
		}
		if len(rec.loginMod) != 1 || rec.loginMod[0].username != "" || rec.loginMod[0].staff != "alice" {
			t.Errorf("::%s: notifications %+v, want one, by alice, for the empty username", cmd, rec.loginMod)
		}

		// One argument is the usage error; a trailing space after it is a
		// second, empty argument.
		p, cc, _, _ = supermodSetup(t)
		handled, out = cheatOutput(t, p, cc, cmd+" bob")
		if handled || !bytes.Contains(out, []byte("Usage: ::"+cmd+" <username> <minutes>")) {
			t.Errorf("::%s bob: handled=%v, wrote %q; want false and the usage line", cmd, handled, out)
		}
		handled, out = cheatOutput(t, p, cc, cmd+" bob ")
		if !handled {
			t.Errorf("::%s bob followed by a space: handled = false, want true (minutes = tryParseInt('', 60))", cmd)
		}
		if want := fmt.Sprintf("Player 'bob' has been %s for 60 minutes.", verb); !bytes.Contains(out, []byte(want)) {
			t.Errorf("::%s bob followed by a space: missing %q; wrote %q", cmd, want, out)
		}
	}
}

// TS :664-682. `::kick ` has one argument, the empty username: nobody is
// called that, and the staff member is told so. goscape answered with the
// usage line.
func TestClientCheat_KickTrailingSpaceLooksUpAnEmptyName(t *testing.T) {
	p, cc, _, _ := supermodSetup(t)

	handled, out := cheatOutput(t, p, cc, "kick ")
	if !handled {
		t.Error("handled: got false, want true (TS :686)")
	}
	if want := "Player '' does not exist or is not logged in."; !bytes.Contains(out, []byte(want)) {
		t.Errorf("missing %q; wrote %q", want, out)
	}
}

// TS :419-425. `::slowreboot ` has one argument that parseInt cannot read:
// 30 seconds, 50 ticks. goscape returned false and scheduled nothing.
func TestClientCheat_SlowRebootTrailingSpaceDefaultsTo30Seconds(t *testing.T) {
	p, cc, s := teleTestPlayer(t)
	s.cfg.NodeProduction = true
	p.staffModLevel = 3
	s.currentTick = 100

	handled, _ := cheatOutput(t, p, cc, "slowreboot ")
	if !handled {
		t.Error("handled: got false, want true (TS :686)")
	}
	if want := 100 + 50; s.shutdownTick != want {
		t.Errorf("shutdownTick: got %d, want %d (ceil(30 * 1000 / 600) ticks from now)", s.shutdownTick, want)
	}
}

// TS :431-452 and :594-615. The username is args[0]; goscape looked up the
// whole rest of the line.
func TestClientCheat_TeleCommandsLookUpTheFirstArgumentOnly(t *testing.T) {
	for cmd, staff := range map[string]int32{"teleto": 2, "teleother": 3} {
		p, cc, _, _ := supermodSetup(t)
		p.staffModLevel = staff

		handled, out := cheatOutput(t, p, cc, cmd+" bob and more")
		if handled {
			t.Errorf("::%s: handled = true, want false (nobody is logged in as bob)", cmd)
		}
		if want := "bob is not logged in."; !bytes.Contains(out, []byte(want)) {
			t.Errorf("::%s: missing %q; wrote %q", cmd, want, out)
		}
	}
}

// TS :493-504. The name is args[0], whatever follows it.
func TestClientCheat_LocaddTakesTheFirstArgument(t *testing.T) {
	p, cc, s := teleTestPlayer(t)
	p.staffModLevel = 3
	const name = "test_dialogue_box"
	s.locTypes = &objtype.LocTypeConfigs{
		Configs:     []*objtype.LocType{{ID: 42, DebugName: name, Width: 1, Length: 1}},
		ConfigNames: map[string]int{name: 0},
	}
	s.zonesTracking = map[*zone.Zone]struct{}{}

	handled, out := cheatOutput(t, p, cc, "locadd "+name+" trailing")
	if !handled {
		t.Error("handled: got false, want true (TS :686)")
	}
	if want := "Loc Added: " + name + " (ID: 42)"; !bytes.Contains(out, []byte(want)) {
		t.Errorf("missing %q; wrote %q", want, out)
	}
}

// TestSplitCheat_LowercasesAsLatin1 pins the lowercasing half of
// `cheat.toLowerCase().split(' ')` (ClientCheatHandler.ts:47 @1d25566c) for
// bytes above 0x7f. The cheat is a Latin-1 string in TS; under bun
// "GIVE \xc9t\xa7X".toLowerCase() is "give \xe9t\xa7x". strings.ToLower
// turned each such byte into U+FFFD.
func TestSplitCheat_LowercasesAsLatin1(t *testing.T) {
	cmd, args := splitCheat("GIVE \xc9t\xa7X")
	if cmd != "give" || len(args) != 1 || args[0] != "\xe9t\xa7x" {
		t.Errorf("splitCheat = %q % x, want \"give\" [e9 74 a7 78]", cmd, args)
	}
}
