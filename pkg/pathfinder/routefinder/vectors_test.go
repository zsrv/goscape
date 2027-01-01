package routefinder

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pathfinder/collision"
	"github.com/zsrv/goscape/pkg/pathfinder/reach"
)

// What Engine-TS answers; testdata/vectors.mts writes it and says how.
//
//go:embed testdata/vectors.txt
var vectors string

// vectorRandom is mulberry32, the generator's source of random numbers. The
// order of the draws is part of the format.
type vectorRandom struct{ state uint32 }

func (r *vectorRandom) next(n int) int {
	r.state += 0x6d2b79f5
	t := r.state
	t = (t ^ t>>15) * (t | 1)
	t ^= t + (t^t>>7)*(t|61)
	return int((t ^ t>>14) % uint32(n))
}

const (
	vectorBase = 3200
	vectorSize = 72
)

var (
	vectorShapes = []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 22, -1, -2}
	vectorExtra  = []int{0, 0, collision.FlagNpcOcc, collision.FlagPlayerOcc, collision.FlagBlockNpcAndPlayers}
)

func (r *vectorRandom) at() int         { return vectorBase + r.next(vectorSize) }
func (r *vectorRandom) of(of []int) int { return of[r.next(len(of))] }
func (r *vectorRandom) level() int {
	if r.next(8) == 0 {
		return 1
	}
	return 0
}

func (r *vectorRandom) change(pf PathFinderAPI, add bool) {
	kind := r.next(16)
	x, z := r.at(), r.at()
	level := r.level()
	a, b := r.next(4), r.next(4)
	blockRange := r.next(2) == 1
	switch {
	case kind < 8:
		pf.ChangeWall(x, z, level, a, b, blockRange, add)
	case kind < 11:
		pf.ChangeLoc(x, z, level, 1+a, 1+b, blockRange, add)
	case kind < 13:
		pf.ChangeFloor(x, z, level, add)
	case kind == 13:
		pf.ChangeNPC(x, z, level, 1+a, add)
	case kind == 14:
		pf.ChangePlayerOcc(x, z, level, 1, add)
	case b == 0:
		pf.ChangeBlock(x, z, level, 1+a, add)
	default:
		pf.ChangeRoof(x, z, level, add)
	}
}

func (r *vectorRandom) world(seed int) PathFinderAPI {
	r.state = uint32(seed)
	pf := NewPathFinderAPI()
	for level := range 2 {
		for x := 0; x < vectorSize; x += 8 {
			for z := 0; z < vectorSize; z += 8 {
				if r.next(25) != 0 {
					pf.Flags.AllocateIfAbsent(vectorBase+x, vectorBase+z, level)
				}
			}
		}
	}
	for range 60 + seed%6*140 {
		add := r.next(6) != 0
		r.change(pf, add)
	}
	return pf
}

// line draws the ends of a line: the source with its size, the destination
// with its width and length, and the flags that block besides.
func (r *vectorRandom) line() (args [8]int) {
	srcX, srcZ := r.at(), r.at()
	size := 1 + r.next(3)
	destX := srcX + r.next(21) - 10
	destZ := srcZ + r.next(21) - 10
	width, length := 1+r.next(3), 1+r.next(3)
	return [8]int{srcX, srcZ, destX, destZ, size, width, length, r.of(vectorExtra)}
}

func vectorCoords(coords []RouteCoordinates) string {
	var s []string
	for _, c := range coords {
		s = append(s, strconv.FormatInt(int64(c.X()-vectorBase), 36)+"."+strconv.FormatInt(int64(c.Z()-vectorBase), 36))
	}
	return strings.Join(s, " ")
}

// The collision map, whether something can be reached from where one stands,
// steps, lines and routes are what Engine-TS makes of the same worlds.
func TestAnswersOfEngineTS(t *testing.T) {
	r := &vectorRandom{}
	var pf PathFinderAPI
	for line := range strings.Lines(vectors) {
		f := strings.SplitN(strings.TrimRight(line, "\n"), " ", 3)
		seed, _ := strconv.Atoi(f[0])
		name, want := f[1], f[2]

		// yesNo compares one answer after the other with the bits of want.
		yesNo := func(ask func() (string, bool)) {
			wrong := 0
			for i := range len(want) * 4 {
				digit, err := strconv.ParseUint(want[i/4:i/4+1], 16, 4)
				if err != nil {
					t.Fatal(err)
				}
				what, got := ask()
				if got == (digit>>(i%4)&1 == 1) {
					continue
				}
				if wrong++; wrong <= 3 {
					t.Errorf("world %d, %s %d (%s) = %v", seed, name, i, what, got)
				}
			}
		}
		coords := func(ask func() (string, []RouteCoordinates)) {
			wrong := 0
			for i, want := range strings.Split(want, ",") {
				what, got := ask()
				if vectorCoords(got) == want {
					continue
				}
				if wrong++; wrong <= 3 {
					t.Errorf("world %d, %s %d (%s):\n got %s\nwant %s", seed, name, i, what, vectorCoords(got), want)
				}
			}
		}

		switch name {
		case "flags":
			pf = r.world(seed)
			hash := uint32(0x811c9dc5)
			for level := range 2 {
				for x := vectorBase - 1; x <= vectorBase+vectorSize; x++ {
					for z := vectorBase - 1; z <= vectorBase+vectorSize; z++ {
						hash = (hash ^ uint32(pf.Flags.Get(x, z, level))) * 0x01000193
					}
				}
			}
			if got := strconv.FormatUint(uint64(hash), 16); got != want {
				t.Fatalf("world %d has other flags: %s, want %s", seed, got, want)
			}
		case "reached":
			yesNo(func() (string, bool) {
				level := r.level()
				srcX, srcZ := r.at(), r.at()
				srcSize := 1 + r.next(3)
				destX, destZ := srcX+r.next(7)-3, srcZ+r.next(7)-3
				width, length := 1+r.next(3), 1+r.next(3)
				angle := r.next(4)
				shape := r.of(vectorShapes)
				access := r.next(2) * r.next(16)
				return fmt.Sprintf("from %d,%d,%d size %d to %d,%d %dx%d angle %d shape %d access %#x", level, srcX, srcZ, srcSize, destX, destZ, width, length, angle, shape, access),
					reach.Reached(pf.Flags, level, srcX, srcZ, destX, destZ, width, length, srcSize, angle, shape, access)
			})
		case "step":
			yesNo(func() (string, bool) {
				level := r.level()
				x, z := r.at(), r.at()
				d := r.next(8)
				if d >= 4 {
					d++
				}
				size := 1 + r.next(4)
				extra := r.of(vectorExtra)
				kind := collision.Type(r.next(5))
				return fmt.Sprintf("%d,%d,%d by %d,%d size %d extra %#x type %d", level, x, z, d%3-1, d/3-1, size, extra, kind),
					pf.StepValidator.CanTravel(level, x, z, d%3-1, d/3-1, size, extra, kind)
			})
		case "sight", "walk":
			ask := pf.LineValidator.HasLineOfSight
			if name == "walk" {
				ask = pf.LineValidator.HasLineOfWalk
			}
			yesNo(func() (string, bool) {
				a := r.line()
				return fmt.Sprint(a), ask(0, a[0], a[1], a[2], a[3], a[4], a[5], a[6], a[7])
			})
		case "route":
			coords(func() (string, []RouteCoordinates) {
				srcX, srcZ, destX, destZ := r.at(), r.at(), r.at(), r.at()
				size := 1 + r.next(4)
				width, length := 1+r.next(3), 1+r.next(3)
				angle := r.next(4)
				shape := r.of(vectorShapes)
				near := r.next(3) != 0
				access := r.next(2) * r.next(16)
				waypoints := 25
				if r.next(4) == 0 {
					waypoints = 3
				}
				kind := collision.Type(r.next(5))
				return fmt.Sprintf("from %d,%d size %d to %d,%d %dx%d angle %d shape %d near %v access %#x waypoints %d type %d", srcX, srcZ, size, destX, destZ, width, length, angle, shape, near, access, waypoints, kind),
					pf.FindPath(0, srcX, srcZ, destX, destZ, size, width, length, angle, shape, near, access, waypoints, kind).Waypoints
			})
		case "naive":
			coords(func() (string, []RouteCoordinates) {
				srcX, srcZ := r.at(), r.at()
				size := 1 + r.next(3)
				width, length := 1+r.next(3), 1+r.next(3)
				apart := r.next(8)
				destX := srcX + size + apart
				if r.next(2) == 1 {
					destX = srcX - width - apart
				}
				destZ := srcZ + r.next(13) - 6
				extra := r.of(vectorExtra)
				kind := collision.Type(r.next(5))
				return fmt.Sprintf("from %d,%d size %d to %d,%d %dx%d extra %#x type %d", srcX, srcZ, size, destX, destZ, width, length, extra, kind),
					pf.FindNaivePath(0, srcX, srcZ, destX, destZ, size, size, width, length, extra, kind).Waypoints
			})
		default:
			t.Fatalf("what is %q?", name)
		}
	}
}
