package pack

import "testing"

// Config keys that came with a later revision are not keys here: a source that
// uses one fails the pack, as an unknown key does (tools/pack/config/codecs
// @ba0a2ae0).
func TestLaterRevisionsKeysAreUnknown(t *testing.T) {
	models := newTestPF("model", map[int]string{0: "m"})
	none := newTestPF("none", nil)
	for _, tc := range []struct {
		config string
		parse  ParseFn
		lines  map[string]string
	}{
		{"npc", parseNpcConfigFor(models, none, none, none, &paramLookups{}, nil), map[string]string{
			"ambient": "1", "contrast": "1", "alwaysontop": "yes",
		}},
		{"obj", parseObjConfigFor(models, none, none, none, &paramLookups{}, nil), map[string]string{
			"resizex": "1", "resizey": "1", "resizez": "1", "ambient": "1", "contrast": "1",
		}},
		{"seq", parseSeqConfigFor(none, none), map[string]string{
			"preanim_move": "delaymove", "postanim_move": "delaymove", "duplicatebehaviour": "0",
		}},
	} {
		for key, value := range tc.lines {
			if v, known, err := tc.parse(key, value); known || err != nil {
				t.Errorf("%s: %s=%s: %v, known %v, %v; want an unknown key", tc.config, key, value, v, known, err)
			}
		}
	}
}
