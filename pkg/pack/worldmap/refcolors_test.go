package worldmap

import "testing"

func TestRefColors_SpotCheck(t *testing.T) {
	t.Parallel()
	if len(refColors) != 79 {
		t.Fatalf("len(refColors) = %d, want 79", len(refColors))
	}
	for _, row := range []int{0, 39, 78} {
		if got, want := refColors[row], spotColors[row]; got != want {
			t.Errorf("row %d = %#x, want %#x", row, got, want)
		}
	}
}

// spotColors are rows of refColors in tools/pack/map/Worldmap.ts @ba0a2ae0.
var spotColors = map[int][2]uint32{
	0:  {0x00000038, 0x009c8f8e}, // cliff
	39: {0x03808427, 0x004e4a82}, // bluefloor2
	78: {0x00b06826, 0x0071673f}, // hive
}
