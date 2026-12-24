package boardfile

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"io"
	"strings"
	"unicode"
)

// A writer comes back by a password that the site made for them and that
// their phone or browser keeps (the design's section 4). Nobody chooses one.
//
// A password has 24 characters in four groups, drawn at random from 32
// letters and digits that do not look alike: 120 bits. That is above the 112
// bits from which a plain fingerprint is enough and no limit on tries is
// needed (NIST SP 800-63B), so the board keeps a plain SHA-256 and nobody can
// lock a writer out by guessing.
const (
	PasswordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	passwordLength   = 24
	passwordGroup    = 6
)

// A mark tells two writers apart who chose the same name. It stands beside
// every name, never changes, and says nothing about the password: it is
// drawn separately. Any mark is 4 to 16 small letters and digits (ValidMark).
// The ones the site makes are six characters of these 32.
const (
	MarkAlphabet = "abcdefghjklmnpqrstuvwxyz23456789"
	MarkLength   = 6
)

// draw returns n characters of a 32-letter alphabet, five random bits each.
// Thirty-two is a power of two, so every character is as likely as any other.
func draw(random io.Reader, alphabet string, n int) (string, error) {
	raw := make([]byte, (n*5+7)/8)
	if _, err := io.ReadFull(random, raw); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i := range out {
		bit := i * 5
		// Five bits, which may lie across two bytes.
		pair := uint16(raw[bit/8]) << 8
		if bit/8+1 < len(raw) {
			pair |= uint16(raw[bit/8+1])
		}
		out[i] = alphabet[(pair>>(11-bit%8))&31]
	}
	return string(out), nil
}

// NewPassword draws a password from random, which is the system's random
// source wherever a real password is made. It is written in four groups:
// K7F2M9-ABCDEF-GHJKLM-NPQRST.
func NewPassword(random io.Reader) (string, error) {
	s, err := draw(random, PasswordAlphabet, passwordLength)
	if err != nil {
		return "", err
	}
	groups := make([]string, 0, passwordLength/passwordGroup)
	for i := 0; i < len(s); i += passwordGroup {
		groups = append(groups, s[i:i+passwordGroup])
	}
	return strings.Join(groups, "-"), nil
}

// NewMark draws a mark for somebody new.
func NewMark(random io.Reader) (string, error) {
	return draw(random, MarkAlphabet, MarkLength)
}

// CanonPassword brings a password that somebody sent into the one shape it
// is compared in: its 24 characters, in capitals, without the dashes or any
// space. It reports false for anything that cannot be a password of ours.
func CanonPassword(s string) (string, bool) {
	s = strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s))
	return s, len(s) == passwordLength && strings.Trim(s, PasswordAlphabet) == ""
}

// PasswordFingerprint is what the board keeps of a password. It is bound to
// the mark, so that the same password under another mark would have another
// fingerprint.
func PasswordFingerprint(mark, canon string) string {
	sum := sha256.Sum256([]byte("farcast board password 1\n" + mark + "\n" + canon))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// A WriterNote is what board/writer/<mark>/<time> says: the fingerprint of
// the password this mark belongs to, or that the password is blocked. The
// latest note of a mark counts, and a block is final.
//
//	password: sha256:5b1e…
//
// or
//
//	blocked: yes
type WriterNote struct {
	Blocked  bool
	Password string // a fingerprint
}

// Format writes the note's object.
func (n WriterNote) Format() []byte {
	if n.Blocked {
		return []byte("blocked: yes\n")
	}
	return []byte("password: " + n.Password + "\n")
}

// ParseWriter reads a writer's note. It reports false for an object that is
// neither a fingerprint nor a block, and such a note opens nothing.
func ParseWriter(data []byte) (WriterNote, bool) {
	if len(data) > MaxObject {
		return WriterNote{}, false
	}
	head, _, ok := lines(strings.ReplaceAll(strings.ToValidUTF8(string(data), ""), "\r\n", "\n"))
	switch {
	case !ok:
	case head["blocked"] == "yes":
		return WriterNote{Blocked: true}, true
	case strings.HasPrefix(head["password"], "sha256:") && len(head["password"]) == len("sha256:")+2*sha256.Size:
		return WriterNote{Password: head["password"]}, true
	}
	return WriterNote{}, false
}

// Opens reports whether the password, in the shape CanonPassword gives, is
// the one this note holds the fingerprint of. It takes the same time whatever
// the answer.
func (n WriterNote) Opens(mark, canon string) bool {
	return !n.Blocked && n.Password != "" &&
		subtle.ConstantTimeCompare([]byte(n.Password), []byte(PasswordFingerprint(mark, canon))) == 1
}

// Username is what a writer's phone or browser keeps beside the password:
// the name they began with and the mark, such as ana-k7f2m9. So no name is
// ever taken, and it need not be secret. Only the mark in it counts.
func Username(name, mark string) string {
	var b strings.Builder
	dash := false
	n := 0
	for _, r := range strings.ToLower(OneLine(name)) {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			dash = b.Len() > 0
			continue
		}
		if n == 24 {
			break
		}
		if dash {
			b.WriteByte('-')
			dash = false
		}
		b.WriteRune(r)
		n++
	}
	if b.Len() == 0 {
		b.WriteString("writer")
	}
	return b.String() + "-" + mark
}

// MarkOfUsername returns the mark a username ends in.
func MarkOfUsername(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.LastIndexByte(s, '-'); i >= 0 {
		s = s[i+1:]
	}
	return s, ValidMark(s)
}
