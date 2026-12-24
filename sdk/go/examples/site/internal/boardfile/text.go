package boardfile

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
)

// Plain drops what is not text: every control character but the line break
// and the tab, and the characters that turn the direction of writing around,
// which can make a line read as something it does not say.
func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case unicode.IsControl(r), r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"))
}

// OneLine is Plain, on one line.
func OneLine(s string) string {
	return strings.Join(strings.Fields(Plain(s)), " ")
}

// Words brings a post's words into the one shape they are stored in: plain
// text, no spaces at the end of a line, no empty lines before the first word
// or after the last, and never more than one empty line in a row. It changes
// nothing in words that already have that shape.
//
// The fingerprint a writer agrees to is taken from this shape, so the site's
// program and the owner's helper find the same one for the same post.
func Words(s string) string {
	var lines []string
	empty := 0
	for line := range strings.SplitSeq(Plain(strings.ToValidUTF8(s, "\uFFFD")), "\n") {
		if line = strings.TrimRight(line, " \t"); strings.TrimSpace(line) == "" {
			empty++
			continue
		}
		if empty > 0 && len(lines) > 0 {
			lines = append(lines, "")
		}
		empty = 0
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// Paragraphs takes a post's words apart at its empty lines, and each
// paragraph at its line breaks. Nothing else in a post has a meaning: an
// address in it is not a link.
func Paragraphs(s string) [][]string {
	var out [][]string
	var lines []string
	for line := range strings.SplitSeq(Words(s), "\n") {
		if line == "" {
			if len(lines) > 0 {
				out = append(out, lines)
				lines = nil
			}
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) > 0 {
		out = append(out, lines)
	}
	return out
}

// Fingerprint is what stands in for a post's text where the text itself must
// not be kept: in the record of what its writer agreed to.
func Fingerprint(words string) string {
	sum := sha256.Sum256([]byte(Words(words)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Heading turns a title into words to read: photos-for-five is shown as
// "Photos for five".
func Heading(title string) string {
	if title == "" {
		return ""
	}
	s := strings.ReplaceAll(title, "-", " ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// lines reads the first lines of an object, "key: value" each, up to the
// first empty line. It returns them, what follows the empty line, and
// whether every line had a colon and none came twice.
func lines(text string) (map[string]string, string, bool) {
	head, rest, _ := strings.Cut(text, "\n\n")
	out := map[string]string{}
	ok := true
	for line := range strings.SplitSeq(strings.TrimRight(head, "\n"), "\n") {
		key, value, colon := strings.Cut(line, ":")
		if _, twice := out[key]; !colon || twice {
			ok = false
			continue
		}
		out[key] = strings.TrimSpace(value)
	}
	return out, rest, ok
}
