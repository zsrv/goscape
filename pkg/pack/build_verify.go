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
	//     spotanim, varp) has no line in its pack/<type>.pack, or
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

// Checksums of the packed client files at Engine-TS @ba0a2ae0. Each is of the
// saved file, not of what is in memory before it is saved.
const (
	TitleCRCMagic     int32 = -430779560  // client file, tools/pack/sprite/Images.ts packTitle
	InterfaceCRCMagic int32 = 1614084464  // client file, tools/pack/interface/Interfaces.ts packInterfaces
	MediaCRCMagic     int32 = -343404987  // client file, tools/pack/sprite/Images.ts packMedia
	TextureCRCMagic   int32 = 1703545114  // client file, tools/pack/sprite/Images.ts packTextures
	WordencCRCMagic   int32 = 1570981179  // client file, tools/pack/media/Client.ts packWordenc
	ModelCRCMagic     int32 = -2000991154 // client file, tools/pack/media/Models.ts packModels
	SoundCRCMagic     int32 = -1532605973 // client file, tools/pack/media/Client.ts packSounds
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
