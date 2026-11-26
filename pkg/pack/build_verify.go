package pack

import (
	"errors"
	"fmt"

	"github.com/zsrv/goscape/pkg/io/packet"
)

// Verify is Engine-TS's three build-verification settings: the environment
// variables BUILD_VERIFY, BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK, all
// `true` by default (src/util/Environment.ts:103-107 @9aadcec4).
//
// The fields are stored inverted so that the zero value is the TS default:
// every check on. A caller has to name a check to switch it off; nothing
// turns verification off by leaving a field out.
type Verify struct {
	// SkipBuild is BUILD_VERIFY=false. With verification on (the default),
	// TS at this pin:
	//
	//   - throws when a packed buffer does not match its pinned checksum:
	//     the eight client config files (config/PackShared.ts:251), the
	//     client interface data (interface/PackClient.ts:19) and the
	//     sounds data (sound/pack.ts:47). There is no checksum on the
	//     title, textures or wordenc archives at this pin;
	//   - throws when a transmitted config (flo, idk, loc, npc, obj, seq,
	//     spotanim, varp) has no line in its pack/<type>.pack
	//     (PackFile.ts:94-115);
	//   - throws when ANY config family's pack/<type>.pack names a config
	//     no source defines (PackFile.ts:117-121 — not limited to the
	//     transmitted families at this pin).
	//
	// With it off none of those fail, and a transmitted config without an
	// id is given the next free one and written back to the .pack file, as
	// TS does for the server-only families (PackFile.ts:84-92, :123-125).
	SkipBuild bool

	// SkipFolder is BUILD_VERIFY_FOLDER=false. With it on, a script must
	// sit in a directory named `scripts`, a config in one named `configs`
	// and an interface in one named `interfaces` — or one level below it
	// (PackFile.ts:149-155, :268-279).
	SkipFolder bool

	// SkipPack is BUILD_VERIFY_PACK=false. With it on, every name in
	// pack/texture.pack must have a .png under textures/ (PackFile.ts:67-73).
	SkipPack bool
}

// DefaultVerify is the TS default: all three settings on.
func DefaultVerify() Verify { return Verify{} }

// NoVerify switches all three settings off. It is what content other than
// the pinned reference tree needs at least in part: the checksums only match
// that tree.
func NoVerify() Verify { return Verify{SkipBuild: true, SkipFolder: true, SkipPack: true} }

// VerifySettings builds a Verify from the three TS settings as TS spells
// them (true = on).
func VerifySettings(verify, verifyFolder, verifyPack bool) Verify {
	return Verify{SkipBuild: !verify, SkipFolder: !verifyFolder, SkipPack: !verifyPack}
}

// Build reports BUILD_VERIFY.
func (v Verify) Build() bool { return !v.SkipBuild }

// Folder reports BUILD_VERIFY_FOLDER.
func (v Verify) Folder() bool { return !v.SkipFolder }

// Pack reports BUILD_VERIFY_PACK.
func (v Verify) Pack() bool { return !v.SkipPack }

// ErrVerify marks an error raised by one of the checks a Verify setting
// switches off, so a caller can tell "the content failed verification" from
// any other pack failure (errors.Is).
var ErrVerify = errors.New("build verification failed")

// verifyError wraps msg so that errors.Is(err, ErrVerify) holds while the
// text stays the TS message.
type verifyError struct{ msg string }

func (e *verifyError) Error() string        { return e.msg }
func (e *verifyError) Is(target error) bool { return target == ErrVerify }

func verifyErrorf(format string, args ...any) error {
	return &verifyError{msg: fmt.Sprintf(format, args...)}
}

// BuildVerify checks that the CRC of the first length bytes of data
// matches expected.
//
// expected is the int32 magic number from TS source (the clientConfigCRC*
// constants, and the interface and sounds magics in their packages).
// Internally we convert to uint32 for packet.CheckCRC.
//
// TS source: Packet.checkcrc(data, 0, length, expected).
func BuildVerify(data []uint8, length int, expected int32) error {
	if !packet.CheckCRC(data, 0, length, uint32(expected)) {
		return fmt.Errorf("CRC mismatch (got=%d want=%d)", int32(packet.GetCRC(data, 0, length)), expected)
	}
	return nil
}

// VerifyChecksum is the TS checksum gate:
//
//	if (Environment.BUILD_VERIFY && !Packet.checkcrc(buf.data, 0, buf.pos, <magic>)) {
//	    throw new Error('<name> checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// name is the word TS puts in front of "checksum mismatch!" — `.if`,
// `.synth`, or a config extension such as `.seq`. At this pin the buffer is
// the packed data BEFORE it goes into its jagfile (PackShared.ts:251,
// PackClient.ts:19, sound/pack.ts:47), not the saved archive. It returns nil
// when v.Build() is off or the checksum matches, and an ErrVerify error
// otherwise; the caller fails the pack with it, before anything is saved or
// reaches the cache, as TS does.
//
// The checksums are hashes of one content tree — the one Engine-TS pins. Any
// other content has to pack with build verification off, as it does in TS.
func VerifyChecksum(v Verify, name string, data []uint8, expected int32) error {
	if !v.Build() {
		return nil
	}
	if err := BuildVerify(data, len(data), expected); err != nil {
		return verifyErrorf("%s checksum mismatch! %v\n"+
			"You can disable this safety check by turning build verification off "+
			"(goscape-cli pack --verify=false, or world.build_verify: false)", name, err)
	}
	return nil
}
