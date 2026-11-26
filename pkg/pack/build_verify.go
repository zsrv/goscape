package pack

import (
	"errors"
	"fmt"

	"github.com/zsrv/goscape/pkg/io/packet"
)

// Verify is Engine-TS's three build-verification settings. At this pin they
// are the environment variables BUILD_VERIFY, BUILD_VERIFY_FOLDER and
// BUILD_VERIFY_PACK, all `true` by default (src/util/Environment.ts:101-105
// @e1dea19f).
//
// The fields are stored inverted so that the zero value is the TS default:
// every check on. A caller has to name a check to switch it off; nothing
// turns verification off by leaving a field out.
type Verify struct {
	// SkipBuild is BUILD_VERIFY=false. With verification on (the default),
	// TS:
	//
	//   - throws when a packed client file does not match its pinned
	//     checksum: the eight client config files (config/PackShared.ts:
	//     251-253, the clientConfigCRC* constants) and the interface archive
	//     (interface/PackClient.ts:16-18). The sounds check is commented out
	//     at this pin (sound/pack.ts:46-48) and there is none for title,
	//     textures or wordenc;
	//   - throws when a transmitted config (flo, idk, loc, npc, obj, seq,
	//     spotanim, varp) has no line in its pack/<type>.pack, or when that
	//     file names a config no source defines (PackFile.ts:94-123).
	//
	// With it off none of those fail, and a transmitted config without an
	// id is given the next free one and written back to the .pack file, as
	// TS does for the server-only families (PackFile.ts:84-92, :125-127).
	SkipBuild bool

	// SkipFolder is BUILD_VERIFY_FOLDER=false. With it on, a script must
	// sit in a directory named `scripts`, a config in one named `configs`
	// and an interface in one named `interfaces` — or one level below it
	// (PackFile.ts:151-157, :267-278).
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
// constants and clientinterface's interface constant). Internally we convert
// to uint32 for packet.CheckCRC.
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
//	if (Environment.BUILD_VERIFY && !Packet.checkcrc(packed.data, 0, packed.pos, <magic>)) {
//	    throw new Error('<name> checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// name is the word TS puts in front of "checksum mismatch!" — a config
// extension such as `.seq`, or `.if` for the interface archive. It returns
// nil when v.Build() is off or the checksum matches, and an ErrVerify error
// otherwise; the caller fails the pack with it, before the file is saved, as
// TS does.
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
