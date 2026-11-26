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
func TestBuildVerifyMagicNumbers_AppearExactlyOnce(t *testing.T) {
	tests := []struct {
		file    string
		literal string
	}{
		{"clientinterface/pack.go", "316858560"},
		{"audio/sound.go", "-1415586973"},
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

// TestVerifyChecksum pins the TS gate every pinned buffer goes through
// (e.g. sound/pack.ts:47-49 @9aadcec4): with the build-verify setting on, a
// buffer whose CRC is not the pinned one throws
// "<name> checksum mismatch!\nYou can disable this safety check by setting
// BUILD_VERIFY=false".
//
// It is not vacuous — one flipped byte fails it — the failure is an error
// (goscape used to print it and carry on), and only the build-verify
// setting switches it off.
func TestVerifyChecksum(t *testing.T) {
	data := []uint8{1, 2, 3, 4, 5, 6, 7, 8}
	good := int32(packet.GetCRC(data, 0, len(data)))

	if err := VerifyChecksum(DefaultVerify(), ".synth", data, good); err != nil {
		t.Fatalf("intact data: %v", err)
	}

	corrupt := append([]uint8(nil), data...)
	corrupt[3] ^= 0x01
	err := VerifyChecksum(DefaultVerify(), ".synth", corrupt, good)
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("corrupted data, verification on: err = %v, want an ErrVerify", err)
	}
	for _, want := range []string{".synth checksum mismatch!", "You can disable this safety check"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}

	// The folder and pack settings do not switch it off...
	if err := VerifyChecksum(Verify{SkipFolder: true, SkipPack: true}, ".synth", corrupt, good); !errors.Is(err, ErrVerify) {
		t.Errorf("folder and pack off: err = %v, want an ErrVerify", err)
	}
	// ...the build setting does.
	if err := VerifyChecksum(Verify{SkipBuild: true}, ".synth", corrupt, good); err != nil {
		t.Errorf("verification off: err = %v, want nil", err)
	}
}
