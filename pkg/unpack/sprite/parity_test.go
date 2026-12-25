package sprite

import (
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/unpack/unpacktest"
)

// TestSpriteMediaParity is the env-gated full sprite-media parity test.
// It requires GOSCAPE_REF289_DIR to point at the engine directory of a
// Server289-ref checkout. Run with:
//
//	GOSCAPE_REF289_DIR=/path/to/Server289-ref/engine \
//	  GOPATH=$TMPDIR/go GOCACHE=$TMPDIR/go-cache \
//	  go test ./pkg/unpack/sprite/ -run TestSpriteMediaParity -v -count=1 -timeout 900s
func TestSpriteMediaParity(t *testing.T) {
	refRoot := unpacktest.RefDir(t)
	contentDir := unpacktest.ContentDir(t)
	scratch := unpacktest.Scratch(t, contentDir)
	cacheDir := unpacktest.CacheDir(t)
	marker := unpacktest.Marker(t)

	err := Media(Options{
		CacheDir: cacheDir,
		SrcDir:   scratch,
	})
	if err != nil {
		t.Fatalf("Media: %v", err)
	}

	content := unpacktest.ChangedSet(t, contentDir, scratch)
	cachePristine := refRoot + "/unpack-ref/cache"
	cache := unpacktest.ChangedSet(t, cachePristine, cacheDir)
	wrote := unpacktest.WroteSince(t, scratch, marker)

	r := unpacktest.Result{
		Content:      content,
		Cache:        cache,
		Wrote:        wrote,
		Stdout:       nil,
		PostDir:      scratch,
		CachePostDir: cacheDir,
	}

	// The frame around the game is written as one image, as the content tree has
	// it since 77056a8b9; upstream's tool, which is older, wrote its pieces.
	const frame = "sprites/back.png"
	if !slices.Contains(r.Wrote, frame) {
		t.Errorf("%s not written", frame)
	}
	r.Wrote = slices.DeleteFunc(r.Wrote, func(p string) bool { return p == frame })
	r.Content = slices.DeleteFunc(r.Content, func(e unpacktest.Entry) bool { return e.Path == frame })
	unpacktest.AssertManifest(t, refRoot, "sprite-media", r)
}

// TestSpriteTexturesParity is the env-gated full sprite-textures parity test.
// It requires GOSCAPE_REF289_DIR to point at the engine directory of a
// Server289-ref checkout. Run with:
//
//	GOSCAPE_REF289_DIR=/path/to/Server289-ref/engine \
//	  GOPATH=$TMPDIR/go GOCACHE=$TMPDIR/go-cache \
//	  go test ./pkg/unpack/sprite/ -run TestSpriteTexturesParity -v -count=1 -timeout 900s
func TestSpriteTexturesParity(t *testing.T) {
	refRoot := unpacktest.RefDir(t)
	contentDir := unpacktest.ContentDir(t)
	scratch := unpacktest.Scratch(t, contentDir)
	cacheDir := unpacktest.CacheDir(t)
	marker := unpacktest.Marker(t)

	err := Textures(Options{
		CacheDir: cacheDir,
		SrcDir:   scratch,
	})
	if err != nil {
		t.Fatalf("Textures: %v", err)
	}

	content := unpacktest.ChangedSet(t, contentDir, scratch)
	cachePristine := refRoot + "/unpack-ref/cache"
	cache := unpacktest.ChangedSet(t, cachePristine, cacheDir)
	wrote := unpacktest.WroteSince(t, scratch, marker)

	r := unpacktest.Result{
		Content:      content,
		Cache:        cache,
		Wrote:        wrote,
		Stdout:       nil,
		PostDir:      scratch,
		CachePostDir: cacheDir,
	}

	unpacktest.AssertManifest(t, refRoot, "sprite-textures", r)
}

// TestSpriteTitleParity is the env-gated full sprite-title parity test.
// It requires GOSCAPE_REF289_DIR to point at the engine directory of a
// Server289-ref checkout. Run with:
//
//	GOSCAPE_REF289_DIR=/path/to/Server289-ref/engine \
//	  GOPATH=$TMPDIR/go GOCACHE=$TMPDIR/go-cache \
//	  go test ./pkg/unpack/sprite/ -run TestSpriteTitleParity -v -count=1 -timeout 900s
func TestSpriteTitleParity(t *testing.T) {
	refRoot := unpacktest.RefDir(t)
	contentDir := unpacktest.ContentDir(t)
	scratch := unpacktest.Scratch(t, contentDir)
	cacheDir := unpacktest.CacheDir(t)
	marker := unpacktest.Marker(t)

	err := Title(Options{
		CacheDir: cacheDir,
		SrcDir:   scratch,
	})
	if err != nil {
		t.Fatalf("Title: %v", err)
	}

	content := unpacktest.ChangedSet(t, contentDir, scratch)
	cachePristine := refRoot + "/unpack-ref/cache"
	cache := unpacktest.ChangedSet(t, cachePristine, cacheDir)
	wrote := unpacktest.WroteSince(t, scratch, marker)

	r := unpacktest.Result{
		Content:      content,
		Cache:        cache,
		Wrote:        wrote,
		Stdout:       nil,
		PostDir:      scratch,
		CachePostDir: cacheDir,
	}

	unpacktest.AssertManifest(t, refRoot, "sprite-title", r)
}
