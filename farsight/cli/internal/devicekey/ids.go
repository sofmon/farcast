package devicekey

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// ObjectKind is a kind of Google object whose ID the device draws: a
// workload identity pool, a provider, a service account, or a project the
// setup makes; or the title of the writer's storage condition, which names
// no object but is drawn the same way.
type ObjectKind int

// The object kinds, each with its ID's length.
const (
	PoolID           ObjectKind = 1 // 32 characters
	ProviderID       ObjectKind = 2 // 32 characters
	ServiceAccountID ObjectKind = 3 // 30 characters
	// ConditionTitle, 30 characters, is the title of the IAM condition under
	// which the writer holds roles/storage.admin (phase 3's condition, D5),
	// drawn per instance by the setup block's generator (D7), with no
	// description. It replaces a fixed title, which every FarCast project's
	// IAM policy would carry. It is a non-secret coordinate, kept in the
	// instance's record and printed into Owner shell blocks, so it is a plain
	// string like the object IDs: it has none of RoleID's formatting rules.
	//
	// D11 trait: a 30-character title of [a-z][a-z0-9]* on a storage.admin
	// binding is one more trait of a FarCast project, beside the object IDs'
	// fixed lengths. The condition's expression still names the farcast-
	// bucket prefix, an existing mark (D11, §9 question 13).
	ConditionTitle ObjectKind = 4
	// ProjectID, 16 characters, is the ID of the project the setup makes for
	// the instance, where the operator asked for a new one (2026-12-24). It
	// is 16 and not the maximum of 30 because the operator compares it by eye
	// with the one Cloud Shell's question names, and types nothing. Its
	// 26 × 36^15 values, about 2^82, leave no practical chance of meeting an
	// ID that is taken. It holds none of projectIDWords.
	//
	// D11 trait: a project whose ID is 16 of [a-z][a-z0-9]*, with no hyphen,
	// is one more trait of a FarCast project, beside the other fixed lengths.
	ProjectID ObjectKind = 5
)

// projectIDWords are the words Google's Resource Manager page names as
// restricted in a project ID, refused or advised against (the page of
// 2026-12-10), and NewObjectID never gives a project ID that holds one,
// wherever in it the word stands. The page names them as examples, not as the
// whole list, so Google may still refuse a drawn ID for a word it does not
// name: the project's create says so then, and a new draw is the way on.
var projectIDWords = []string{"google", "ssl", "undefined", "null"}

// The two alphabets an object ID is drawn from: a lowercase letter first,
// then lowercase letters and digits.
const (
	idFirstAlphabet = "abcdefghijklmnopqrstuvwxyz"
	idRestAlphabet  = "abcdefghijklmnopqrstuvwxyz0123456789"
)

// maxObjectIDBytes bounds how many bytes one call of NewObjectID may read:
// the rejected ones included, and those of every project ID drawn again. A
// uniform source exceeds it with a probability far below 2^-1000, or far below
// 2^-500 for a project ID; a source that keeps giving the same high byte, or
// the same restricted word, is refused rather than read for ever.
const maxObjectIDBytes = 1024

// objectIDLen is kind's length, the kind's maximum [MGMT] but for a project's
// (ProjectID says why); 0 for no kind.
func objectIDLen(kind ObjectKind) int {
	switch kind {
	case PoolID, ProviderID:
		return 32
	case ServiceAccountID, ConditionTitle:
		return 30
	case ProjectID:
		return 16
	}
	return 0
}

// restricted reports whether id is one farcast knows Google restricts for
// kind: a project ID that holds one of projectIDWords. No other kind restricts
// a word.
func restricted(kind ObjectKind, id string) bool {
	if kind != ProjectID {
		return false
	}
	for _, w := range projectIDWords {
		if strings.Contains(id, w) {
			return true
		}
	}
	return false
}

// NewObjectID draws an ID for kind: a lowercase letter, then [a-z0-9] to the
// kind's length. It has no hyphen and no fixed prefix, and is never "gcp-".
// [MGMT]: pool and provider IDs are 4–32 of [a-z0-9-], not starting gcp-; an
// account ID is 6–30, a letter first, and so is a project ID, which may hold
// hyphens too. A condition title takes the account's shape: IAM bounds a
// title's length only [inf], and one alphabet for every draw is one shape
// check fewer where a block renders it. Each character is drawn by rejection
// sampling from rnd's bytes: a byte is used only below the largest multiple of
// the alphabet's size (26 for the first character, 36 after), so no character
// is likelier than another.
//
// A project ID that holds one of projectIDWords is dropped whole and drawn
// again, so every ID that holds none is as likely as another.
//
// The lengths are the kinds' maxima, but for a project's. A fixed length is
// one more profile trait (spec v2 §7, deviation 14).
//
// It reads, each round, as many bytes as characters are still to be drawn, so
// it never reads a byte past the last one the ID it gives uses.
func NewObjectID(kind ObjectKind, rnd io.Reader) (string, error) {
	n := objectIDLen(kind)
	if n == 0 {
		return "", fmt.Errorf("devicekey: no object kind %d", int(kind))
	}
	if rnd == nil {
		return "", errors.New("devicekey: an object ID needs a random source")
	}
	out := make([]byte, 0, n)
	buf := make([]byte, n)
	read := 0
	for len(out) < n {
		need := n - len(out)
		if read+need > maxObjectIDBytes {
			return "", errors.New("devicekey: the random source gave too many unusable bytes for an object ID")
		}
		if _, err := io.ReadFull(rnd, buf[:need]); err != nil {
			return "", fmt.Errorf("devicekey: draw an object ID: %w", err)
		}
		read += need
		for _, b := range buf[:need] {
			alphabet := idRestAlphabet
			if len(out) == 0 {
				alphabet = idFirstAlphabet
			}
			size := len(alphabet)
			if int(b) >= 256-256%size {
				continue // above the largest multiple of size: biased, so skipped
			}
			out = append(out, alphabet[int(b)%size])
		}
		if len(out) == n && restricted(kind, string(out)) {
			out = out[:0] // drawn again, within the same bound
		}
	}
	return string(out), nil
}
