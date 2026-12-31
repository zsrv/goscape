package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
)

func TestItemsOf(t *testing.T) {
	coins := objtype.NewObjType(0)
	coins.Name, coins.DebugName, coins.Stackable = "Coins", "coins", true
	nameless := objtype.NewObjType(2)
	nameless.DebugName, nameless.Cost, nameless.Members, nameless.Tradeable = "template_note", 0, true, false

	got := itemsOf(&objtype.ObjTypeConfigs{Configs: []*objtype.ObjType{coins, nil, nameless}})
	want := []item{
		{ID: 0, Name: "Coins", DebugName: "coins", Cost: 1, Tradeable: true, Stackable: true},
		{ID: 2, DebugName: "template_note", Members: true},
	}
	if got.Revision != revision.Expected || len(got.Items) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got.Items[i] != want[i] {
			t.Errorf("item %d = %+v, want %+v", i, got.Items[i], want[i])
		}
	}
}

// TestItems_FromAPackedCache reads the cache the server would, when there is one.
func TestItems_FromAPackedCache(t *testing.T) {
	cacheDir := filepath.Join("..", "..", "data", "pack")
	if _, err := os.Stat(filepath.Join(cacheDir, "server", "obj.dat")); err != nil {
		t.Skipf("no packed cache: %v", err)
	}
	out := filepath.Join(t.TempDir(), "items.json")
	var stdout, stderr bytes.Buffer
	if code := dispatch([]string{"items", "--cache", cacheDir, "--out", out}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d: %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("wrote to standard output as well: %.80q", stdout.String())
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got itemList
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, o := range got.Items {
		if o.DebugName == "coins" {
			if o.Name != "Coins" || !o.Stackable {
				t.Errorf("coins = %+v", o)
			}
			return
		}
	}
	t.Errorf("no coins among %d items", len(got.Items))
}

func TestItems_Errors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
		says string
	}{
		{"no cache", nil, 2, "--cache is required"},
		{"unknown flag", []string{"--no-such-flag"}, 2, "no-such-flag"},
		{"not a cache", []string{"--cache", t.TempDir()}, 1, "load the params"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runItems(tc.args, &stdout, &stderr); code != tc.code {
				t.Errorf("exit code %d, want %d", code, tc.code)
			}
			if !strings.Contains(stderr.String(), tc.says) {
				t.Errorf("says %q, want %q in it", stderr.String(), tc.says)
			}
		})
	}
}
