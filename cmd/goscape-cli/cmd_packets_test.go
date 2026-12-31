package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

func TestPackets(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := dispatch([]string{"packets"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	var got packetList
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Revision != revision.Expected {
		t.Errorf("revision %d, want %d", got.Revision, revision.Expected)
	}
	if len(got.FromServer) != len(server.AllOps()) {
		t.Errorf("%d packets from the server, want %d", len(got.FromServer), len(server.AllOps()))
	}
	for direction, list := range map[string][]packetType{"client": got.FromClient, "server": got.FromServer} {
		if len(list) == 0 {
			t.Errorf("no packets from the %s", direction)
		}
		last := -1
		for _, p := range list {
			if p.Opcode <= last || p.Opcode > 255 {
				t.Errorf("from the %s: opcode %d after %d", direction, p.Opcode, last)
			}
			last = p.Opcode
			if p.Name == "" || p.Size < -2 {
				t.Errorf("from the %s: %+v", direction, p)
			}
		}
	}
	// One of each kind that every revision has, by name since the numbers move.
	sizes := map[string]int{}
	for _, p := range got.FromServer {
		sizes[p.Name] = p.Size
	}
	for name, size := range map[string]int{"LOGOUT": 0, "MESSAGE_GAME": -1, "PLAYER_INFO": -2} {
		if s, ok := sizes[name]; !ok || s != size {
			t.Errorf("%s has size %d (there: %t), want %d", name, s, ok, size)
		}
	}
}

func TestPackets_CannotWrite(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := runPackets([]string{"--out", filepath.Join(t.TempDir(), "none", "packets.json")}, &stdout, &stderr); code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	if !strings.HasPrefix(stderr.String(), "packets: ") || stdout.Len() != 0 {
		t.Errorf("stderr %q, stdout %q", stderr.String(), stdout.String())
	}
}
