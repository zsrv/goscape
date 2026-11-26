package clientinterface

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pack"
)

func TestPack_BytePinned(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	scriptsDir := filepath.Join(src, "scripts")
	packDir := filepath.Join(src, "pack")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	// interface.pack registers two ids:
	//   0 = mychat (the root interface)
	//   1 = mychat:layer1 (a child layer)
	if err := os.WriteFile(filepath.Join(packDir, "interface.pack"), []byte("0=mychat\n1=mychat:layer1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "interface.order"), []byte("0\n1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Empty .pack files for cross-domain registries.
	for _, name := range []string{"obj", "model", "seq", "varp"} {
		if err := os.WriteFile(filepath.Join(packDir, name+".pack"), []byte(""), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}

	body := "[layer1]\ntype=layer\nwidth=100\nheight=100\n"
	if err := os.WriteFile(filepath.Join(scriptsDir, "mychat.if"), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile mychat.if: %v", err)
	}

	reg := &pack.Registry{SrcDir: src, Verify: pack.NoVerify()}
	out := filepath.Join(tmp, "out")
	if err := Pack(reg, src, out); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	jag, err := jagfile.LoadJagfile(filepath.Join(out, "client", "interface"))
	if err != nil {
		t.Fatalf("LoadJagfile: %v", err)
	}
	if _, err := jag.Read("data"); err != nil {
		t.Errorf("Read \"data\": %v", err)
	}

	serverPath := filepath.Join(out, "server", "interface.dat")
	info, err := os.Stat(serverPath)
	if err != nil {
		t.Errorf("Stat %q: %v", serverPath, err)
	} else if info.Size() == 0 {
		t.Errorf("%q is empty", serverPath)
	}
}

// TestPack_StringFieldsRoundTrip pins that string fields written by
// clientinterface.Pack are readable by objtype.LoadComponentTypes —
// i.e. writer-pjstr matches reader-gjstr (both LF=10 per TS Packet.ts).
//
// Surfaced during smoke-pack T7 real-Content shakedown 2026-05-17:
// writer used PJStrNUL (NUL terminator) which made gjstr (LF) read past
// the intended string boundary, misaligning all subsequent fields and
// eventually causing G2 to panic on EOF in parseComponentTypes' script
// loop. Synthetic fixtures with no string-bearing components had hidden
// the bug.
func TestPack_StringFieldsRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	scriptsDir := filepath.Join(src, "scripts")
	packDir := filepath.Join(src, "pack")
	if err := os.MkdirAll(scriptsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if err := os.WriteFile(filepath.Join(packDir, "interface.pack"),
		[]byte("0=mychat\n1=mychat:label1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile interface.pack: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "interface.order"),
		[]byte("0\n1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile interface.order: %v", err)
	}
	for _, name := range []string{"obj", "model", "seq", "varp"} {
		if err := os.WriteFile(filepath.Join(packDir, name+".pack"), []byte(""), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}

	// comType=text uses pjstr for text+activetext; pins both terminators.
	body := "[label1]\ntype=text\nwidth=100\nheight=20\ntext=hello world\nactivetext=goodbye\n"
	if err := os.WriteFile(filepath.Join(scriptsDir, "mychat.if"), []byte(body), 0o644); err != nil {
		t.Fatalf("WriteFile mychat.if: %v", err)
	}

	reg := &pack.Registry{SrcDir: src, Verify: pack.NoVerify()}
	out := filepath.Join(tmp, "out")
	if err := Pack(reg, src, out); err != nil {
		t.Fatalf("Pack: %v", err)
	}

	configs, err := objtype.LoadComponentTypes(out)
	if err != nil {
		t.Fatalf("LoadComponentTypes: %v (panic-EOF if terminator mismatch)", err)
	}
	if configs == nil || len(configs.Configs) < 2 {
		t.Fatalf("LoadComponentTypes returned %d configs, want >=2", len(configs.Configs))
	}
	label := configs.Configs[1]
	if label == nil {
		t.Fatalf("configs[1] is nil")
	}
	if label.Text != "hello world" {
		t.Errorf("label.Text = %q, want %q", label.Text, "hello world")
	}
	if label.ActiveText != "goodbye" {
		t.Errorf("label.ActiveText = %q, want %q", label.ActiveText, "goodbye")
	}
}

// TestAtoiOr0 pins JavaScript parseInt semantics for the interface
// numerics (interface/PackShared.ts: `client.p2(parseInt(src.x))` and
// friends), observed through the uint32 a p4 write stores. Expectations
// are `new DataView(...).setUint32(0, parseInt(s))` under Node 24.
//
// The previous implementation was strconv.Atoi with a hex branch: it read
// "12px", " 7", "1.9" and "-0x10" as 0 where parseInt reads 12, 7, 1 and
// -16. (It also returned 0xFF000000 pre-wrapped to int32; the stored
// uint32 is the same either way, which is what this test now compares.)
func TestAtoiOr0(t *testing.T) {
	tests := []struct {
		in   string
		want uint32
	}{
		{"", 0},
		{"0", 0},
		{"123", 123},
		{"-7", 4294967289},
		{"0xFF0000", 0xFF0000},
		{"0xFFFFFF", 0xFFFFFF},
		{"0X00FF00", 0x00FF00},
		{"0xff0000", 0xff0000},
		{"0xFF000000", 0xFF000000},
		{"abc", 0},
		{"0xZZ", 0},
		{"12px", 12},
		{" 7", 7},
		{"1.9", 1},
		{"-0x10", 4294967280},
		{"+5", 5},
		{"010", 10},
		{"4294967301", 5},
	}
	for _, tt := range tests {
		if got := uint32(atoiOr0(tt.in)); got != tt.want {
			t.Errorf("uint32(atoiOr0(%q)) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestPack_MissingSrcReturnsNil(t *testing.T) {
	tmp := t.TempDir()
	reg := &pack.Registry{SrcDir: filepath.Join(tmp, "src"), Verify: pack.NoVerify()}
	if err := Pack(reg, filepath.Join(tmp, "src"), filepath.Join(tmp, "out")); err != nil {
		t.Errorf("Pack: %v, want nil", err)
	}
}

// TestPack_VerifyRejectsForeignArchive pins TS interface/PackClient.ts:14-25
// @e1dea19f:
//
//	const { client, server } = packInterface();
//	if (<build verify on> && !Packet.checkcrc(client.data, 0, client.pos, <magic>)) {
//	    throw new Error('.if checksum mismatch!...');
//	}
//	jag.write('data', client);
//	jag.save('data/pack/client/interface');
//	...
//	server.save('data/pack/server/interface.dat');
//
// Under the TS default (a Registry's zero Verify) an interface set other
// than the pinned one fails the pack before either file is saved; with
// build verification off both are written. goscape used to log the mismatch
// and write them anyway.
func TestPack_VerifyRejectsForeignArchive(t *testing.T) {
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	scriptsDir := filepath.Join(src, "scripts")
	packDir := filepath.Join(src, "pack")
	for _, d := range []string{scriptsDir, packDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
	for name, body := range map[string]string{
		"interface.pack":  "0=mychat\n1=mychat:layer1\n",
		"interface.order": "0\n1\n",
		"obj.pack":        "", "model.pack": "", "seq.pack": "", "varp.pack": "",
	} {
		if err := os.WriteFile(filepath.Join(packDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("WriteFile %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(scriptsDir, "mychat.if"), []byte("[layer1]\ntype=layer\nwidth=100\nheight=100\n"), 0o644); err != nil {
		t.Fatalf("WriteFile mychat.if: %v", err)
	}
	out := filepath.Join(tmp, "out")
	saved := []string{filepath.Join(out, "client", "interface"), filepath.Join(out, "server", "interface.dat")}

	pack.ClearFsCache()
	err := Pack(&pack.Registry{SrcDir: src}, src, out)
	if !errors.Is(err, pack.ErrVerify) || !strings.Contains(err.Error(), ".if checksum mismatch!") {
		t.Fatalf("Pack(build verify on) = %v, want the TS checksum error as a pack.ErrVerify", err)
	}
	for _, f := range saved {
		if _, statErr := os.Stat(f); statErr == nil {
			t.Errorf("%s was saved although verification failed", f)
		}
	}

	// Only that one setting switches it.
	pack.ClearFsCache()
	if err := Pack(&pack.Registry{SrcDir: src, Verify: pack.Verify{SkipFolder: true, SkipPack: true}}, src, out); !errors.Is(err, pack.ErrVerify) {
		t.Fatalf("Pack(folder and pack rules off) = %v, want a pack.ErrVerify", err)
	}

	pack.ClearFsCache()
	if err := Pack(&pack.Registry{SrcDir: src, Verify: pack.Verify{SkipBuild: true}}, src, out); err != nil {
		t.Fatalf("Pack(build verify off) = %v, want nil", err)
	}
	for _, f := range saved {
		if _, statErr := os.Stat(f); statErr != nil {
			t.Errorf("%s missing after an unverified pack: %v", f, statErr)
		}
	}
}
