package pack

import (
	"errors"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
)

func TestBuildVerify_OK(t *testing.T) {
	data := []uint8("hello world")
	crc := packet.GetCRC(data, 0, len(data))
	if err := BuildVerify(data, len(data), int32(crc)); err != nil {
		t.Errorf("BuildVerify: %v, want nil", err)
	}
}

func TestBuildVerify_Mismatch(t *testing.T) {
	data := []uint8("hello world")
	wrong := int32(0x7fffffff) // any value extremely unlikely to match CRC32 of "hello world"
	if err := BuildVerify(data, len(data), wrong); err == nil {
		t.Errorf("BuildVerify(wrong CRC): err=nil, want non-nil")
	}
}

// TestVerifyChecksum pins the TS gate every pinned client file goes through
// (config/PackShared.ts:251-253, interface/PackClient.ts:16-18 @e1dea19f):
//
//	if (Environment.BUILD_VERIFY && !Packet.checkcrc(client.data, 0, client.pos, <magic>)) {
//	    throw new Error('<name> checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// It is not vacuous — one flipped byte fails it — the failure is an error
// (goscape used to print the interface mismatch and carry on, and did not
// check the configs), and only BUILD_VERIFY switches it off.
func TestVerifyChecksum(t *testing.T) {
	data := []uint8("the client file as packed")
	good := int32(packet.GetCRC(data, 0, len(data)))
	if err := VerifyChecksum(DefaultVerify(), ".obj", data, good); err != nil {
		t.Fatalf("intact data: %v", err)
	}

	corrupt := append([]uint8(nil), data...)
	corrupt[3] ^= 0x01
	err := VerifyChecksum(DefaultVerify(), ".obj", corrupt, good)
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("corrupted data, BUILD_VERIFY on: err = %v, want an ErrVerify", err)
	}
	for _, want := range []string{".obj checksum mismatch!", "You can disable this safety check"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}

	// BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK do not switch it off...
	if err := VerifyChecksum(Verify{SkipFolder: true, SkipPack: true}, ".obj", corrupt, good); !errors.Is(err, ErrVerify) {
		t.Errorf("folder and pack off: err = %v, want an ErrVerify", err)
	}
	// ...BUILD_VERIFY does.
	if err := VerifyChecksum(Verify{SkipBuild: true}, ".obj", corrupt, good); err != nil {
		t.Errorf("BUILD_VERIFY off: err = %v, want nil", err)
	}
}

// TestVerify_ZeroValueIsTheTSDefault pins the defaults of
// src/util/Environment.ts:101-105 @e1dea19f — BUILD_VERIFY,
// BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK all true — as the zero Verify, so
// that a Registry or PackFile built without naming one verifies everything.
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
