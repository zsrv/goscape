package world

import (
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/packall"
	"github.com/zsrv/goscape/pkg/zone"
)

// newMapWorld is a world with the reference's configs and its map, npcs and
// ground objs, started as NewServer starts one.
func newMapWorld(t *testing.T) (*Server, string) {
	t.Helper()
	cacheDir := ref225CacheDir(t)
	// goscape's loose maps, whose names give the order the squares are loaded in
	// and with it the npcs' ids, next to the reference's client files.
	dir := t.TempDir()
	for name, target := range map[string]string{
		"server": filepath.Join(packTestServerMapsLoose(t), "server"),
		"client": filepath.Join(cacheDir, "client"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}

	s := newTestServerWithCachePath(t, cacheDir)
	s.cfg.NodeMembers = true
	s.zonesTracking = map[*zone.Zone]struct{}{}
	if err := s.Reload(true); err != nil {
		t.Fatal(err)
	}
	s.gamemap = gamemap.New(discardLogger())
	s.gamemap.SetMembers(true)
	s.gamemap.SetLocTypes(s.locTypes)
	s.gamemap.SetObjTypes(s.objTypes)
	if err := s.gamemap.Init(dir); err != nil {
		t.Fatal(err)
	}
	s.spawnStaticNpcs()
	s.populateStaticLocsIntoZones()
	s.populateStaticObjsIntoZones()
	return s, filepath.Join(dir, "server", "maps")
}

// TestApplyMapChanges_ReferenceBehaviour makes the edits of
// tools/serverdiff/ts/lift/mapchange.ts and compares what is in the square
// afterwards, tile by tile and in the zones' own order, with what the
// reference has. An edit that is taken back leaves the world as it was, but for
// the npcs' ids.
func TestApplyMapChanges_ReferenceBehaviour(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("testdata", "ts225_mapchange.txt"))
	if err != nil {
		t.Fatal(err)
	}
	s, maps := newMapWorld(t)
	file := func(part, xz string) []byte {
		b, err := os.ReadFile(filepath.Join(maps, part+xz))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	var got strings.Builder
	show := func(label string) { fmt.Fprintf(&got, "%s: %s\n", label, describeSquare(s)) }
	edit := func(parts string, from, to func(part string) []byte) {
		ch := packall.MapChange{X: 50, Z: 50}
		for _, p := range strings.Split(parts, "") {
			e := &packall.Edit{Old: from(p), New: to(p)}
			switch p {
			case "m":
				ch.Land = e
			case "l":
				ch.Locs = e
			case "n":
				ch.Npcs = e
			case "o":
				ch.Objs = e
			}
		}
		s.applyMapChanges([]packall.MapChange{ch})
		clear(s.mapUpdatePlayers)
	}
	a := func(p string) []byte { return file(p, "50_50") }
	b := func(p string) []byte { return file(p, "50_51") }
	none := func(string) []byte { return nil }

	show("start")
	for _, parts := range []string{"n", "o", "ml", "mlno"} {
		edit(parts, a, b)
		show(parts + " of 50_51")
		s.mapUpdateTick = -1
		edit(parts, b, a)
		show(parts + " back")
		s.mapUpdateTick = -1
	}
	edit("mlno", a, none)
	show("gone")
	edit("mlno", none, a)
	show("back")

	for i, line := range strings.Split(strings.TrimSpace(got.String()), "\n") {
		if ref := strings.Split(string(want), "\n")[i]; line != ref {
			t.Errorf("goscape   %s\nreference %s", line, ref)
		}
	}
}

func describeSquare(s *Server) string {
	var flags, locs, objs, npcs []string
	blocked := 0
	for level := range 4 {
		for x := 50*64 - 8; x < 51*64+8; x++ {
			for z := 50*64 - 8; z < 51*64+8; z++ {
				flag := s.gamemap.Pathfinder.Flags.Get(x, z, level)
				if flag != 0 {
					blocked++
				}
				flags = append(flags, fmt.Sprintf("%x", uint32(flag)))
			}
		}
		for x := 50 * 64; x < 51*64; x += 8 {
			for z := 50 * 64; z < 51*64; z += 8 {
				zn := s.zoneMap.Get(level, x, z)
				for _, l := range zn.Locs {
					locs = append(locs, fmt.Sprintf("%d %d %d %d %d %d %v", l.Level, l.X, l.Z, l.Type(), l.Shape(), l.Angle(), l.IsActive))
				}
				for _, o := range zn.Objs {
					objs = append(objs, fmt.Sprintf("%d %d %d %d %d %v", o.Level, o.X, o.Z, o.Type, o.Count, o.IsActive))
				}
			}
		}
	}
	for _, n := range s.npcLoop {
		if n.startX>>6 == 50 && n.startZ>>6 == 50 {
			npcs = append(npcs, fmt.Sprintf("%d %d %d %d %d", n.nid, n.typeId, n.startLevel, n.startX, n.startZ))
		}
	}
	crc := func(lines []string) string {
		return fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(strings.Join(lines, "\n"))))
	}
	timer := "-"
	if s.mapUpdateTick != -1 {
		timer = fmt.Sprint(s.mapUpdateTick - s.currentTick)
	}
	return fmt.Sprintf("%d tiles %s | %d locs %s | %d objs %s | %d npcs %s | timer %s", blocked, crc(flags), len(locs), crc(locs), len(objs), crc(objs), len(npcs), crc(npcs), timer)
}

// What the players notice of an edit: the countdown, and that it ends in a
// logout; who comes in meanwhile has the new map and stays. An edit of npcs or
// objs alone disturbs nobody, and the objs appear and disappear at once.
func TestApplyMapChanges_Players(t *testing.T) {
	s, maps := newMapWorld(t)
	s.worldVars = worldVarsView{s: s}
	s.currentTick = 100
	file := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(maps, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	online := func(name string) *Player {
		p, _ := newTestPlayer(t)
		p.username = name
		p.client.server = s
		p.lastResponse, p.lastConnected = s.currentTick, s.currentTick
		if err := s.addPlayer(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	there := func(p *Player) bool { return p.slot != -1 && s.players.get(p.slot) == p }

	was := online("was_here")
	objs := &packall.Edit{Old: file("o50_50"), New: file("o50_51")}
	s.applyMapChanges([]packall.MapChange{{X: 50, Z: 50, Objs: objs, Npcs: &packall.Edit{Old: file("n50_50"), New: file("n50_51")}}})
	if s.mapUpdateTick != -1 || len(s.mapUpdatePlayers) != 0 {
		t.Fatal("an edit of npcs and objs started the countdown")
	}
	if len(s.zonesTracking) == 0 {
		t.Error("no zone tells its players of the changed objs")
	}

	land := &packall.Edit{Old: file("m50_50"), New: file("m50_50")}
	s.applyMapChanges([]packall.MapChange{{X: 50, Z: 50, Land: land, Locs: &packall.Edit{Old: file("l50_50"), New: file("l50_51")}}})
	if s.mapUpdateTick != 109 {
		t.Fatalf("mapUpdateTick = %d, want 109", s.mapUpdateTick)
	}
	came := online("came_later")

	for ; s.currentTick < 109; s.currentTick++ {
		if s.loggedOutForMap(was) {
			t.Fatalf("logged out on tick %d, the countdown ends on 109", s.currentTick)
		}
	}
	was.lastResponse, came.lastResponse = 109, 109
	was.lastConnected, came.lastConnected = 109, 109
	s.processLogouts()
	if there(was) || !there(came) {
		t.Errorf("after the countdown: was_here online %v, came_later online %v; want false, true", there(was), there(came))
	}
	s.processMapUpdate()
	if s.mapUpdateTick != -1 || len(s.mapUpdatePlayers) != 0 {
		t.Errorf("still waiting (tick %d, %d players) although everybody has left", s.mapUpdateTick, len(s.mapUpdatePlayers))
	}
}
