package pack

import (
	"errors"
	"fmt"

	"github.com/zsrv/goscape/pkg/io/packet"
)

// Verify is Engine-TS's three build-verification settings: `build.verify`,
// `build.verifyFolder` and `build.verifyPack` in data/config/world.json, all
// `true` by default (src/util/WorldConfig.ts:138-140 @ 1d25566c). A legacy
// .env spells them BUILD_VERIFY, BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK
// (:272-274), the name TS's own error text still uses.
//
// The fields are stored inverted so that the zero value is the TS default:
// every check on. A caller has to name a check to switch it off; nothing
// turns verification off by leaving a field out.
type Verify struct {
	// SkipBuild is `build.verify = false`. With verification on (the
	// default), TS:
	//
	//   - throws when a packed archive does not match its pinned checksum:
	//     title, interface, textures, wordenc, sounds (the *CRCMagic
	//     constants below) and the nine client config files
	//     (config/PackShared.ts:313);
	//   - throws when a transmitted config (flo, idk, loc, npc, obj, seq,
	//     spotanim, varp, varbit) has no line in its pack/<type>.pack, or
	//     when that file names a config no source defines
	//     (PackFile.ts:162-181).
	//
	// With it off none of those fail, and a transmitted config without an
	// id is given the next free one and written back to the .pack file, as
	// TS does for the server-only families (PackFile.ts:143-151, :184-186).
	SkipBuild bool

	// SkipFolder is `build.verifyFolder = false`. With it on, a script must
	// sit in a directory named `scripts`, a config in one named `configs`
	// and an interface in one named `interfaces` — or one level below it
	// (PackFile.ts:227-233, :384-395).
	SkipFolder bool

	// SkipPack is `build.verifyPack = false`. With it on, every name in
	// pack/texture.pack must have a .png under textures/ (PackFile.ts:120-126).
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

// Build reports `build.verify`.
func (v Verify) Build() bool { return !v.SkipBuild }

// Folder reports `build.verifyFolder`.
func (v Verify) Folder() bool { return !v.SkipFolder }

// Pack reports `build.verifyPack`.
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

// VerifyErrorf is an error of a check that `build.verify` switches off, with
// the text TS gives it.
func VerifyErrorf(format string, args ...any) error {
	return verifyErrorf(format+"\n"+verifyHint, args...)
}

const verifyHint = "You can disable this safety check by turning build verification off " +
	"(goscape-cli pack --verify=false, or world.build_verify: false)"

func verifyErrorf(format string, args ...any) error {
	return &verifyError{msg: fmt.Sprintf(format, args...)}
}

// BuildVerify checks that the CRC of the first length bytes of data
// matches expected.
//
// expected is the int32 magic number from TS source (the *CRCMagic and
// clientConfigCRC* constants). Internally we convert to uint32 for
// packet.CheckCRC.
//
// TS source: Packet.checkcrc(data, 0, length, expected).
func BuildVerify(data []uint8, length int, expected int32) error {
	if !packet.CheckCRC(data, 0, length, uint32(expected)) {
		return fmt.Errorf("CRC mismatch (got=%d want=%d)", int32(packet.GetCRC(data, 0, length)), expected)
	}
	return nil
}

// Archive CRC magics for the packed cache archives, as pinned by Engine-TS
// 8139461a. Each is the CRC of the FINAL FILE BYTES — the saved jagfile read
// back off disk — not of the in-memory buffer before jag.save.
//
// That relocation is the substance of the upstream change: the checks used to
// run against the pre-save Packet (interface at PackClient.ts:36-38 and synth
// at sound/pack.ts:58-60 @4c95f87e), which is why the interface and synth
// constants both changed value. Title, textures and wordenc had no gate at all
// before. The superseded pre-save values are recorded in the history comment
// on TestBuildVerifyMagicNumbers_AppearExactlyOnce.
//
// The values were confirmed empirically against goscape's own byte-parity
// output at Engine-TS 1d25566c / Content 2b62ae68d.
const (
	TitleCRCMagic     int32 = 1187152444  // archive (0, 1) — TS sprite/title.ts:48
	InterfaceCRCMagic int32 = 531876099   // archive (0, 3) — TS interface/PackClient.ts:45
	MediaCRCMagic     int32 = -374324307  // archive (0, 4) — TS sprite/Images.ts packMedia @fba2f4a3
	TextureCRCMagic   int32 = -1826159457 // archive (0, 6) — TS sprite/textures.ts:39
	WordencCRCMagic   int32 = 1385372455  // archive (0, 7) — TS chat/pack.ts:9
	SoundCRCMagic     int32 = 392114586   // archive (0, 8) — TS sound/pack.ts:64
)

// VerifyChecksum is the TS checksum gate:
//
//	if (Environment.build.verify && !Packet.checkcrc(packed, 0, packed.length, <magic>)) {
//	    throw new Error('<name> checksum mismatch!\nYou can disable this safety check by setting BUILD_VERIFY=false');
//	}
//
// name is the word TS puts in front of "checksum mismatch!" — `title`,
// `interface`, `textures`, `wordenc`, `sounds`, or a config extension such as
// `.seq`. It returns nil when v.Build() is off or the checksum matches, and an
// ErrVerify error otherwise; the caller fails the pack with it, before the
// archive reaches the cache, as TS does.
//
// The checksums are hashes of one content tree — the one Engine-TS pins. Any
// other content has to pack with build verification off, as it does in TS.
func VerifyChecksum(v Verify, name string, data []uint8, expected int32) error {
	if !v.Build() {
		return nil
	}
	if err := BuildVerify(data, len(data), expected); err != nil {
		return VerifyErrorf("%s checksum mismatch! %v", name, err)
	}
	return nil
}
