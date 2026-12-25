// pkg/pack/nai_213_buildverify_pins_test.go
package pack

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
)

// TestBuildVerifyMagicNumbers_AppearExactlyOnce pins that each archive CRC
// magic is declared exactly once, in pkg/pack/build_verify.go. Guards against
// silent removal or a stray duplicate literal drifting out of sync.
//
// They are the numbers of Engine-TS @ba0a2ae0 (tools/pack/sprite/Images.ts,
// tools/pack/interface/Interfaces.ts, tools/pack/media/Client.ts).
func TestBuildVerifyMagicNumbers_AppearExactlyOnce(t *testing.T) {
	raw, err := os.ReadFile("build_verify.go")
	if err != nil {
		t.Fatalf("ReadFile build_verify.go: %v", err)
	}
	src := string(raw)

	for _, literal := range []string{
		"-430779560",  // title
		"1614084464",  // interface
		"1703545114",  // textures
		"-343404987",  // media
		"-2000991154", // models
		"1570981179",  // wordenc
		"-1532605973", // sounds
	} {
		if count := strings.Count(src, literal); count != 1 {
			t.Errorf("%q in build_verify.go: count=%d, want 1", literal, count)
		}
	}
}

// TestArchiveCRCMagicsAreDistinct guards the copy-paste failure mode: two
// archives sharing a constant would make one of the gates vacuous.
func TestArchiveCRCMagicsAreDistinct(t *testing.T) {
	magics := map[string]int32{
		"title":     TitleCRCMagic,
		"interface": InterfaceCRCMagic,
		"textures":  TextureCRCMagic,
		"media":     MediaCRCMagic,
		"models":    ModelCRCMagic,
		"wordenc":   WordencCRCMagic,
		"sounds":    SoundCRCMagic,
	}
	seen := map[int32]string{}
	for name, v := range magics {
		if prev, dup := seen[v]; dup {
			t.Errorf("%s and %s share CRC magic %d", prev, name, v)
		}
		seen[v] = name
	}
}

// TestVerifyChecksum pins the TS gate every pinned archive goes through
// (e.g. sprite/title.ts:48-50 @1d25566c):
//
//	if (Environment.build.verify && !Packet.checkcrc(packed, 0, packed.length, <magic>)) {
//	    throw new Error('<name> checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// It is not vacuous — one flipped byte fails it — the failure is an error
// (goscape used to print it and carry on: VerifyArchive), and only
// build.verify switches it off.
func TestVerifyChecksum(t *testing.T) {
	data := []uint8{1, 2, 3, 4, 5, 6, 7, 8}
	good := int32(packet.GetCRC(data, 0, len(data)))

	if err := VerifyChecksum(DefaultVerify(), "title", data, good); err != nil {
		t.Fatalf("intact data: %v", err)
	}

	corrupt := append([]uint8(nil), data...)
	corrupt[3] ^= 0x01
	err := VerifyChecksum(DefaultVerify(), "title", corrupt, good)
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("corrupted data, build.verify on: err = %v, want an ErrVerify", err)
	}
	for _, want := range []string{"title checksum mismatch!", "You can disable this safety check"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}

	// build.verifyFolder and build.verifyPack do not switch it off...
	if err := VerifyChecksum(Verify{SkipFolder: true, SkipPack: true}, "title", corrupt, good); !errors.Is(err, ErrVerify) {
		t.Errorf("folder and pack off: err = %v, want an ErrVerify", err)
	}
	// ...build.verify does.
	if err := VerifyChecksum(Verify{SkipBuild: true}, "title", corrupt, good); err != nil {
		t.Errorf("build.verify off: err = %v, want nil", err)
	}
}

// TestVerify_ZeroValueIsTheTSDefault pins the defaults of
// src/util/WorldConfig.ts:138-140 @1d25566c — verify, verifyFolder and
// verifyPack all true — as the zero Verify, so that a Registry or PackFile
// built without naming one verifies everything.
func TestVerify_ZeroValueIsTheTSDefault(t *testing.T) {
	for name, v := range map[string]Verify{"zero": {}, "DefaultVerify": DefaultVerify(), "VerifySettings(true...)": VerifySettings(true, true, true)} {
		if !v.Build() || !v.Folder() || !v.Pack() {
			t.Errorf("%s = %+v, want every check on", name, v)
		}
	}
	if v := NoVerify(); v.Build() || v.Folder() || v.Pack() {
		t.Errorf("NoVerify() = %+v, want every check off", v)
	}
	if v := VerifySettings(false, true, true); v.Build() || !v.Folder() || !v.Pack() {
		t.Errorf("VerifySettings(false, true, true) = %+v", v)
	}
	if v := VerifySettings(true, false, true); !v.Build() || v.Folder() || !v.Pack() {
		t.Errorf("VerifySettings(true, false, true) = %+v", v)
	}
	if v := VerifySettings(true, true, false); !v.Build() || !v.Folder() || v.Pack() {
		t.Errorf("VerifySettings(true, true, false) = %+v", v)
	}
	if (&Registry{}).Verify != DefaultVerify() || (&PackFile{}).Verify != DefaultVerify() {
		t.Error("a zero Registry / PackFile must carry the TS default")
	}
}

// TestBuildVerify_BUILD_VERIFY_NotPresent ensures we don't leak the
// TS env-var name (BUILD_VERIFY) into any client-stage package; all
// CRC gating goes through pack.BuildVerify.
func TestBuildVerify_BUILD_VERIFY_NotPresent(t *testing.T) {
	for _, p := range []string{
		"clientinterface/pack.go",
		"audio/sound.go",
		"sprites/sprites.go",
		"graphics/pack.go",
	} {
		path := filepath.Join(p)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), "BUILD_VERIFY") {
			t.Errorf("%q contains forbidden identifier BUILD_VERIFY", path)
		}
	}
}
