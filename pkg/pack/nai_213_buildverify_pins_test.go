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

// TestBuildVerifyMagicNumbers_AppearExactlyOnce pins that the two CRC
// magic numbers from TS PackClient.ts and sound/pack.ts appear exactly
// once each, in their expected locations. Guards against silent removal
// or duplication.
//
// Rev-244 (9aadcec4): interface CRC updated from -2146838800 (225) →
// 316858560 (PackClient.ts:21). Sound CRC updated from -1570057128 (225
// placeholder) to the active value -1415586973.
// Rev-245.2 (3c16994c): interface CRC updated from 316858560 →
// 587792799 (PackClient.ts:19) to reflect swappable + activeovercolour.
// Sound CRC returns to pre-244 value: -1415586973 → -1570057128
// (sound/pack.ts:47 @ 3c16994c).
// Rev-254 (2e3bcf43): interface CRC updated from 587792799 →
// 1728499832 (PackClient.ts:19) alongside script ops 14-20. Sound CRC
// updated from -1570057128 → 831919863 (sound/pack.ts:47 @ 2e3bcf43).
func TestBuildVerifyMagicNumbers_AppearExactlyOnce(t *testing.T) {
	tests := []struct {
		file    string
		literal string
	}{
		{"clientinterface/pack.go", "1728499832"},
		{"audio/sound.go", "831919863"},
	}
	for _, tc := range tests {
		path := filepath.Join(tc.file)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("ReadFile %q: %v", path, err)
			continue
		}
		count := strings.Count(string(raw), tc.literal)
		if count != 1 {
			t.Errorf("%q in %q: count=%d, want 1", tc.literal, path, count)
		}
	}
}

// TestVerifyChecksum pins the TS gate every pinned checksum goes through
// (e.g. interface/PackClient.ts:19-21 @2e3bcf43):
//
//	if (Environment.BUILD_VERIFY && !Packet.checkcrc(client.data, 0, client.pos, <magic>)) {
//	    throw new Error('.if checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// It is not vacuous — one flipped byte fails it — the failure is an error
// (goscape used to print it and carry on), and only BUILD_VERIFY switches
// it off.
func TestVerifyChecksum(t *testing.T) {
	data := []uint8{1, 2, 3, 4, 5, 6, 7, 8}
	good := int32(packet.GetCRC(data, 0, len(data)))

	if err := VerifyChecksum(DefaultVerify(), ".if", data, good); err != nil {
		t.Fatalf("intact data: %v", err)
	}

	corrupt := append([]uint8(nil), data...)
	corrupt[3] ^= 0x01
	err := VerifyChecksum(DefaultVerify(), ".if", corrupt, good)
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("corrupted data, BUILD_VERIFY on: err = %v, want an ErrVerify", err)
	}
	for _, want := range []string{".if checksum mismatch!", "You can disable this safety check"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}

	// BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK do not switch it off...
	if err := VerifyChecksum(Verify{SkipFolder: true, SkipPack: true}, ".if", corrupt, good); !errors.Is(err, ErrVerify) {
		t.Errorf("folder and pack off: err = %v, want an ErrVerify", err)
	}
	// ...BUILD_VERIFY does.
	if err := VerifyChecksum(Verify{SkipBuild: true}, ".if", corrupt, good); err != nil {
		t.Errorf("BUILD_VERIFY off: err = %v, want nil", err)
	}
}

// TestVerify_ZeroValueIsTheTSDefault pins the defaults of
// src/util/Environment.ts:96-100 @2e3bcf43 — BUILD_VERIFY,
// BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK all true — as the zero Verify,
// so that a Registry or PackFile built without naming one verifies
// everything.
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
