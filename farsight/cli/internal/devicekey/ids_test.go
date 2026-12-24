package devicekey

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"
)

// TestObjectIDShapes: each kind's length, a letter first, [a-z0-9] after,
// never gcp-, and 1,000 draws all distinct; a condition title is drawn as an
// account ID is, and a project ID at 16 characters.
func TestObjectIDShapes(t *testing.T) {
	for kind, n := range map[ObjectKind]int{PoolID: 32, ProviderID: 32, ServiceAccountID: 30, ConditionTitle: 30, ProjectID: 16} {
		seen := map[string]bool{}
		for range 1000 {
			id, err := NewObjectID(kind, rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			if len(id) != n {
				t.Fatalf("kind %d: %d characters, want %d", kind, len(id), n)
			}
			if id[0] < 'a' || id[0] > 'z' {
				t.Fatalf("kind %d: the first character is not a lowercase letter", kind)
			}
			for i := 1; i < len(id); i++ {
				if c := id[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') {
					t.Fatalf("kind %d: character %d is outside [a-z0-9]", kind, i)
				}
			}
			if strings.HasPrefix(id, "gcp-") || strings.Contains(id, "-") {
				t.Fatalf("kind %d: a hyphen or the gcp- prefix", kind)
			}
			if seen[id] {
				t.Fatalf("kind %d: a repeated draw", kind)
			}
			seen[id] = true
		}
	}
	cr := &countingReader{}
	for _, kind := range []ObjectKind{0, 6, -1} {
		if _, err := NewObjectID(kind, cr); err == nil {
			t.Errorf("NewObjectID(%d) succeeded", kind)
		}
	}
	if cr.reads != 0 {
		t.Errorf("a refused kind read the random source %d times", cr.reads)
	}
	if _, err := NewObjectID(PoolID, failingReader{}); err == nil {
		t.Error("a failing reader gave an object ID")
	}
	if _, err := NewObjectID(PoolID, bytes.NewReader(bytes.Repeat([]byte{0xff}, 4096))); err == nil {
		t.Error("a source of unusable bytes gave an object ID")
	}
}

// TestObjectIDRejectsBiasedBytes: bytes at or above the largest multiple of
// the alphabet's size are skipped, so a stream of them then valid bytes draws
// what the valid bytes alone draw.
func TestObjectIDRejectsBiasedBytes(t *testing.T) {
	valid := make([]byte, 512)
	if _, err := (&detStream{seed: "devicekey-test/object-id"}).Read(valid); err != nil {
		t.Fatal(err)
	}
	biased := []byte{252, 253, 254, 255, 255, 252, 254}
	for _, kind := range []ObjectKind{PoolID, ProviderID, ServiceAccountID, ConditionTitle, ProjectID} {
		want, err := NewObjectID(kind, bytes.NewReader(valid))
		if err != nil {
			t.Fatal(err)
		}
		got, err := NewObjectID(kind, bytes.NewReader(append(bytes.Clone(biased), valid...)))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("kind %d: %q after biased bytes, %q without; the biased bytes were used", kind, got, want)
		}
	}

	// The first character skips 234 to 255 (26 × 9 = 234); the rest skip 252
	// to 255 (36 × 7 = 252), and use 234 to 251.
	first := append([]byte{240, 233, 5}, make([]byte, 31)...)
	if got, err := NewObjectID(PoolID, bytes.NewReader(first)); err != nil || got != "zf"+strings.Repeat("a", 30) {
		t.Errorf("NewObjectID = %q, %v; want 240 skipped, 233 → z, 5 → f, then a", got, err)
	}
	rest := append([]byte{0, 252, 251, 234}, make([]byte, 29)...)
	if got, err := NewObjectID(PoolID, bytes.NewReader(rest)); err != nil || got != "a9s"+strings.Repeat("a", 29) {
		t.Errorf("NewObjectID = %q, %v; want 252 skipped, 251 → 9, 234 → s", got, err)
	}

	// It reads no byte past the last it uses.
	exact := bytes.NewReader(append(append(bytes.Clone(biased), valid[:40]...), 0x42))
	id, err := NewObjectID(PoolID, exact)
	if err != nil {
		t.Fatal(err)
	}
	if len(id) != 32 {
		t.Fatal(id)
	}
	if exact.Len() == 0 {
		t.Error("NewObjectID read past what it used")
	}
}

// TestConditionTitleIsDrawnFromRnd: a condition title is drawn from the
// caller's rnd, as the other IDs are: the same stream gives the same title,
// and it is the account ID's draw from that stream, 30 characters.
func TestConditionTitleIsDrawnFromRnd(t *testing.T) {
	stream := func() *detStream { return &detStream{seed: "devicekey-test/condition-title"} }
	a, err := NewObjectID(ConditionTitle, stream())
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewObjectID(ConditionTitle, stream())
	if err != nil {
		t.Fatal(err)
	}
	sa, err := NewObjectID(ServiceAccountID, stream())
	if err != nil {
		t.Fatal(err)
	}
	if a != b || a != sa || len(a) != 30 {
		t.Errorf("titles %q and %q, account ID %q: want one 30-character draw", a, b, sa)
	}
	if _, err := NewObjectID(ConditionTitle, nil); err == nil {
		t.Error("a condition title with no random source")
	}
	if _, err := NewObjectID(ConditionTitle, failingReader{}); err == nil {
		t.Error("a condition title from a failing source")
	}
}

// drawBytes are bytes NewObjectID draws id from, one for each character: a
// letter's place in both alphabets, and a digit's in the second.
func drawBytes(id string) []byte {
	out := make([]byte, len(id))
	for i := range len(id) {
		out[i] = byte(strings.IndexByte(idRestAlphabet, id[i]))
	}
	return out
}

// repeatReader gives its bytes again and again, and counts what was read. It
// fails far past any bound, so a draw with none fails its test, not the clock.
type repeatReader struct {
	give []byte
	read int
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.read > 1<<20 {
		return 0, errors.New("the draw reads for ever")
	}
	for i := range p {
		p[i] = r.give[r.read%len(r.give)]
		r.read++
	}
	return len(p), nil
}

// TestProjectIDHoldsNoRestrictedWord: a project ID that holds a word Google
// restricts in one, wherever it stands, is dropped whole and drawn again, as
// often as that happens; one that only comes near such a word is given as it
// is drawn; and no other kind's ID is drawn again for one.
func TestProjectIDHoldsNoRestrictedWord(t *testing.T) {
	const good = "k7m2q9x4b1n8v3c6"
	var words [][]byte
	for _, word := range []string{"google", "ssl", "undefined", "null"} {
		pad := strings.Repeat("a", 16-len(word))
		for where, id := range map[string]string{
			"first": word + pad, "in the middle": pad[:3] + word + pad[3:], "last": pad + word,
		} {
			words = append(words, drawBytes(id))
			src := bytes.NewReader(append(append(drawBytes(id), drawBytes(good)...), 1))
			if got, err := NewObjectID(ProjectID, src); err != nil || got != good {
				t.Errorf("%q %s: NewObjectID = %q, %v; want the next draw, %q", word, where, got, err, good)
			}
			if src.Len() != 1 {
				t.Errorf("%q %s: %d bytes left of the source; want the one past the draw that was given", word, where, src.Len())
			}
		}
	}

	// Every one of them before the good draw, and a word whose bytes a
	// skipped byte parts, which is a word all the same.
	all := append(bytes.Join(words, nil), drawBytes(good)...)
	if got, err := NewObjectID(ProjectID, bytes.NewReader(all)); err != nil || got != good {
		t.Errorf("after %d restricted draws: NewObjectID = %q, %v; want %q", len(words), got, err, good)
	}
	parted := append(append(drawBytes("aaaaagoo"), 255), drawBytes("gleaaaaa"+good)...)
	if got, err := NewObjectID(ProjectID, bytes.NewReader(parted)); err != nil || got != good {
		t.Errorf("a word parted by a skipped byte: NewObjectID = %q, %v; want %q", got, err, good)
	}

	for _, near := range []string{"goog1egoglegoole", "aassaslasls5slaa", "undefine0ndefine", "nulnu11unllaaaaa"} {
		if got, err := NewObjectID(ProjectID, bytes.NewReader(drawBytes(near))); err != nil || got != near {
			t.Errorf("NewObjectID = %q, %v; want %q as drawn", got, err, near)
		}
	}
	pool := "googlesslundefinednull" + strings.Repeat("a", 10)
	if got, err := NewObjectID(PoolID, bytes.NewReader(drawBytes(pool))); err != nil || got != pool {
		t.Errorf("a pool's ID = %q, %v; want %q as drawn", got, err, pool)
	}
}

// TestProjectIDRedrawsAreBounded: one bound covers every draw of one call. A
// source that gives nothing but a restricted word is refused within it, one
// that parts each such draw with unusable bytes too, and the last draw the
// bound has room for is still given; a source that fails after a restricted
// draw gives no ID.
func TestProjectIDRedrawsAreBounded(t *testing.T) {
	word := drawBytes("aaaaagoogleaaaaa")
	for what, give := range map[string][]byte{
		"a word alone":               word,
		"a word and unusable bytes":  append(bytes.Repeat([]byte{255}, 9), word...),
		"a word parted by a skipped": append(append(bytes.Clone(word[:7]), 254), word[7:]...),
	} {
		src := &repeatReader{give: give}
		got, err := NewObjectID(ProjectID, src)
		if err == nil || got != "" {
			t.Errorf("%s: NewObjectID = %q, %v; want a refusal", what, got, err)
		}
		if err != nil && strings.Contains(err.Error(), "google") {
			t.Errorf("%s: the refusal quotes the draw: %v", what, err)
		}
		if src.read > maxObjectIDBytes || src.read < maxObjectIDBytes-16 {
			t.Errorf("%s: %d bytes read; want all the bound of %d allows and no more", what, src.read, maxObjectIDBytes)
		}
	}

	const good = "k7m2q9x4b1n8v3c6"
	rounds := maxObjectIDBytes / len(word)
	last := append(bytes.Repeat(word, rounds-1), drawBytes(good)...)
	if got, err := NewObjectID(ProjectID, bytes.NewReader(last)); err != nil || got != good {
		t.Errorf("the last draw within the bound: NewObjectID = %q, %v; want %q", got, err, good)
	}
	past := append(bytes.Repeat(word, rounds), drawBytes(good)...)
	if got, err := NewObjectID(ProjectID, bytes.NewReader(past)); err == nil || got != "" {
		t.Errorf("the first draw past the bound: NewObjectID = %q, %v; want a refusal", got, err)
	}

	if got, err := NewObjectID(ProjectID, io.MultiReader(bytes.NewReader(word), failingReader{})); err == nil || got != "" {
		t.Errorf("a source that fails after a restricted draw: NewObjectID = %q, %v; want a failure", got, err)
	}
}
