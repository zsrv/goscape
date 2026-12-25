// Package graphics ports packModels of tools/pack/media/Models.ts (@ba0a2ae0):
// the client's archive of every model, animation frame and animation base, and
// the server's table of how long each frame lasts.
package graphics

import (
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

// streams are the files of the archive, in the order they have there. What
// belongs together in a source file is spread over several of them.
var streams = []string{
	"base_label",
	"ob_point1", "ob_point2", "ob_point3", "ob_point4", "ob_point5",
	"ob_head", "base_head",
	"frame_head", "frame_tran1", "frame_tran2",
	"ob_vertex1", "ob_vertex2",
	"frame_del", "base_type",
	"ob_face1", "ob_face2", "ob_face3", "ob_face4", "ob_face5",
	"ob_axis",
}

// Pack writes <outDir>/client/models and <outDir>/server/frame_del.dat from
// <srcDir>/models and the pack/{base,anim,model}.{pack,order} files, when any
// of these is newer than what is there. The .order files say what goes in and
// in which order; an entry without a source file is left out with a warning.
//
// Under `build.verify` (reg.Verify) the archive must be the original one
// (pack.ModelCRCMagic).
//
// A content tree without a models directory packs nothing (goscape only).
func Pack(reg *pack.Registry, srcDir, outDir string) error {
	modelsSrc := filepath.Join(srcDir, "models")
	if !pack.FileExists(modelsSrc) {
		return nil
	}
	clientOut := filepath.Join(outDir, "client", "models")
	delaysOut := filepath.Join(outDir, "server", "frame_del.dat")
	if !stale(srcDir, clientOut) && !stale(srcDir, delaysOut) {
		return nil
	}

	basePack, err := reg.EnsureBase()
	if err != nil {
		return err
	}
	animPack, err := reg.EnsureAnim()
	if err != nil {
		return err
	}
	modelPack, err := reg.EnsureModel()
	if err != nil {
		return err
	}

	p := packer{
		srcDir:  srcDir,
		sources: map[string]string{},
		streams: map[string]*packet.Packet{},
	}
	for _, file := range pack.ListFiles(modelsSrc) {
		p.sources[filepath.Base(file)] = file
	}
	for _, name := range streams {
		p.streams[name] = packet.Alloc(5)
	}

	if err := p.each(basePack, ".base", "base_head", p.base); err != nil {
		return err
	}
	delays := make([]byte, animPack.Max)
	if err := p.each(animPack, ".frame", "frame_head", func(id int, data []byte) error {
		return p.frame(id, data, delays)
	}); err != nil {
		return err
	}
	if err := p.each(modelPack, ".ob2", "ob_head", p.model); err != nil {
		return err
	}

	jag := jagfile.NewEmptyJagfile(false)
	for _, name := range streams {
		jag.Write(name+".dat", p.streams[name])
	}
	for _, dest := range []string{clientOut, delaysOut} {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
	}
	if err := jag.Save(clientOut); err != nil {
		return err
	}
	data, err := os.ReadFile(clientOut)
	if err != nil {
		return fmt.Errorf("graphics.Pack: read client/models: %w", err)
	}
	if err := pack.VerifyChecksum(reg.Verify, "models", data, pack.ModelCRCMagic); err != nil {
		return err
	}
	return os.WriteFile(delaysOut, delays, 0o644)
}

// stale reports whether anything the archive is made of is newer than out.
func stale(srcDir, out string) bool {
	if pack.ShouldBuildFileAny(filepath.Join(srcDir, "models"), out) {
		return true
	}
	for _, kind := range []string{"base", "anim", "model"} {
		for _, ext := range []string{".pack", ".order"} {
			if file := filepath.Join(srcDir, "pack", kind+ext); pack.FileExists(file) && pack.ShouldBuildFile(file, out) {
				return true
			}
		}
	}
	return false
}

type packer struct {
	srcDir  string
	sources map[string]string // by file name
	streams map[string]*packet.Packet
}

// each writes the header of a kind of file, how many there are and, but for
// the models, the highest id, and has every one of them encoded.
func (p *packer) each(names *pack.PackFile, ext, header string, encode func(id int, data []byte) error) error {
	order := pack.LoadOrder(filepath.Join(p.srcDir, "pack", names.Type+".order"))
	present := slices.DeleteFunc(order, func(id int) bool {
		name := names.GetByID(id)
		if _, ok := p.sources[name+ext]; ok {
			return false
		}
		slog.Warn(fmt.Sprintf("missing %s %s (%d)", names.Type, name, id))
		return true
	})

	head := p.streams[header]
	head.P2(uint16(len(present)))
	if names.Type != "model" {
		highest := 0
		for _, id := range present {
			highest = max(highest, id)
		}
		head.P2(uint16(highest))
	}

	for _, id := range present {
		file := p.sources[names.GetByID(id)+ext]
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := encode(id, data); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	return nil
}

// A part is a run of bytes of a source file and the stream it goes to.
type part struct {
	stream string
	length int
}

// split writes the parts data starts with to their streams.
func (p *packer) split(data []byte, parts []part) error {
	for _, part := range parts {
		if part.length > len(data) {
			return fmt.Errorf("the file is too short for its %s", part.stream)
		}
		p.streams[part.stream].PData(data[:part.length])
		data = data[part.length:]
	}
	return nil
}

// footer is the last n bytes of a source file, which say how long its parts
// are.
func footer(data []byte, n int) ([]byte, error) {
	if len(data) < n {
		return nil, fmt.Errorf("the file is %d bytes long, its footer alone is %d", len(data), n)
	}
	return data[len(data)-n:], nil
}

func (p *packer) base(id int, data []byte) error {
	foot, err := footer(data, 4)
	if err != nil {
		return err
	}
	types := int(binary.BigEndian.Uint16(foot))
	labels := int(binary.BigEndian.Uint16(foot[2:]))

	p.streams["base_head"].P2(uint16(id))
	p.streams["base_head"].P1(uint8(types))
	return p.split(data, []part{{"base_type", types}, {"base_label", labels}})
}

func (p *packer) frame(id int, data, delays []byte) error {
	foot, err := footer(data, 8)
	if err != nil {
		return err
	}
	parts := []part{{stream: "frame_head"}, {stream: "frame_tran1"}, {stream: "frame_tran2"}, {stream: "frame_del"}}
	pos := 0
	for i := range parts {
		if parts[i].stream == "frame_del" && id < len(delays) && pos < len(data) {
			delays[id] = data[pos]
		}
		parts[i].length = int(binary.BigEndian.Uint16(foot[2*i:]))
		pos += parts[i].length
	}
	return p.split(data, parts)
}

func (p *packer) model(id int, data []byte) error {
	foot, err := footer(data, 18)
	if err != nil {
		return err
	}
	length := func(at int) int { return int(binary.BigEndian.Uint16(foot[at:])) }
	when := func(cond bool, n int) int {
		if cond {
			return n
		}
		return 0
	}
	vertices, faces := length(0), length(2)
	textured, info, priorities, alpha, faceLabels, vertexLabels := foot[4], foot[5], foot[6], foot[7], foot[8], foot[9]

	p.streams["ob_head"].P2(uint16(id))
	p.streams["ob_head"].PData(foot[:10])
	return p.split(data, []part{
		{"ob_point1", vertices},
		{"ob_vertex2", faces},
		{"ob_face3", when(priorities == 255, faces)},
		{"ob_face5", when(faceLabels == 1, faces)},
		{"ob_face2", when(info == 1, faces)},
		{"ob_point5", when(vertexLabels == 1, vertices)},
		{"ob_face4", when(alpha == 1, faces)},
		{"ob_vertex1", length(16)},
		{"ob_face1", faces * 2},
		{"ob_axis", int(textured) * 6},
		{"ob_point2", length(10)},
		{"ob_point3", length(12)},
		{"ob_point4", length(14)},
	})
}
