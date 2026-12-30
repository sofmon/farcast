//go:build walk

package gke

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sofmon/farcast/planck"
)

// The step of the free test of Google's certificate authority (ADR 0026,
// Phases, P3; docs/runbooks/adr-0026-free-certificate-test.md) that takes the
// first block's last line. It gives Google's own answer to the code that
// `farcast publish add` reads such an answer with, so it shows whether that code
// can. The two secrets go into a file for the next step.

// certificateLine is the first block's last line without its spaces. Whether the
// characters in it are the ones that farcast expects is for farcast to say.
var certificateLine = regexp.MustCompile(`c1:([^:]+):([^:]+):([^:]+):([^:]+):(sa|you)`)

// readCertificateLine finds the first block's last line in what the operator
// copied, the newest one if there are several. It gives the two answers as
// Google sent them, and who was given them. A narrow window may have broken it.
func readCertificateLine(copied string) (answers [2]externalAccountKey, who string, err error) {
	text := strings.Join(strings.Fields(copied), "")
	all := certificateLine.FindAllStringSubmatchIndex(text, -1)
	if len(all) == 0 {
		return answers, "", errors.New("the first block's last line is not here, or a part of it is missing")
	}
	last := all[len(all)-1]
	if strings.Contains(text[last[1]:], "c1:") {
		return answers, "", errors.New("the newest line is not whole. Copy it again")
	}
	f := certificateLine.FindStringSubmatch(text[last[0]:last[1]])
	return [2]externalAccountKey{{f[1], f[2]}, {f[3], f[4]}}, f[5], nil
}

// harmless are the beginnings of the first block's other lines. Only such lines
// are shown: the question names the project, and the last line holds the secrets.
var harmless = regexp.MustCompile(`^(API |writer |your |Asking as |  after \d|secret: |second secret: |Test setup |Stopped|The answer |Cloud Shell: |Nothing was changed)`)

// kinds says of what a text is made, and nothing else of it.
func kinds(s string) string {
	var out []string
	for _, k := range []struct{ name, class string }{
		{"capital letters", "[A-Z]"}, {"small letters", "[a-z]"}, {"digits", "[0-9]"}, {"-", "-"}, {"_", "_"},
		{"+", `\+`}, {"/", "/"}, {"=", "="}, {"something else", `[^A-Za-z0-9_+/=-]`},
	} {
		if regexp.MustCompile(k.class).MatchString(s) {
			out = append(out, k.name)
		}
	}
	return fmt.Sprintf("%d characters of %s", len(s), strings.Join(out, ", "))
}

// walkSecrets shows the harmless lines of what the operator copied, and writes the
// secrets of the last one into file.
func walkSecrets(t *testing.T, copied, file string, out io.Writer) error {
	t.Helper()
	for l := range strings.Lines(copied) {
		if l = strings.TrimRight(l, " \r\n"); harmless.MatchString(l) {
			_, _ = fmt.Fprintf(out, "the block: %s\n", l)
		}
	}
	answers, who, err := readCertificateLine(copied)
	if err != nil {
		return err
	}
	var secrets []planck.CertificateAccountSecret
	for i, a := range answers {
		body, err := json.Marshal(map[string]string{"keyId": a.KeyID, "b64MacKey": a.B64MacKey})
		if err != nil {
			return err
		}
		outer, first := unwrap(a.B64MacKey)
		inner, second := unwrap(string(outer))
		_, _ = fmt.Fprintf(out, "SEEN     secret %d: the name has %s; the key has %s, which hold %d bytes (%v), and these hold %d more (%v)\n",
			i+1, kinds(a.KeyID), kinds(a.B64MacKey), len(outer), first, len(inner), second)
		c, _ := newWireClient(t, jsonReply(http.StatusOK, string(body)))
		s, err := (&provider{cfg: planck.Config{Project: "my-proj"}, regAPI: c}).NewCertificateAccountSecret(context.Background(), true)
		if err != nil {
			_, _ = fmt.Fprintf(out, "NO       secret %d: farcast cannot read it: %v\n", i+1, err)
			return errors.New("a secret cannot be read")
		}
		_, _ = fmt.Fprintf(out, "OK       secret %d: farcast reads it, and takes %d bytes as the key\n", i+1, len(s.Key()))
		secrets = append(secrets, s)
	}
	if secrets[0].Name == secrets[1].Name || bytes.Equal(secrets[0].Key(), secrets[1].Key()) {
		_, _ = fmt.Fprintln(out, "NO       two requests gave two secrets")
		return errors.New("the two secrets are the same")
	}
	_, _ = fmt.Fprintln(out, "OK       two requests gave two secrets")

	type stored struct {
		Name string
		Key  []byte
	}
	b, err := json.Marshal([]stored{{secrets[0].Name, secrets[0].Key()}, {secrets[1].Name, secrets[1].Key()}})
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, b, 0o600); err != nil {
		return err
	}
	// The rest of the run goes on with what the human was given.
	if who != "sa" {
		_, _ = fmt.Fprintln(out, "NO       the service account was given them. The block's own line says whether it was refused")
		return errNotGiven
	}
	_, _ = fmt.Fprintln(out, "OK       the service account was given them")
	return nil
}

var errNotGiven = errors.New("the secrets are here, but the service account was not given them")

// TestWalkCertificateSecrets takes it on its standard input, so that it is in no
// list of processes and in no history.
//
//	pbpaste | FARCAST_WALK=1 FARCAST_WALK_CA_DIR=<directory> <this test binary> -test.run '^TestWalkCertificateSecrets$'
func TestWalkCertificateSecrets(t *testing.T) {
	if os.Getenv("FARCAST_WALK") != "1" {
		t.Skip("a step of the free certificate test; see the runbook")
	}
	dir := os.Getenv("FARCAST_WALK_CA_DIR")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 || !filepath.IsAbs(dir) {
		t.Fatal("FARCAST_WALK_CA_DIR is not a directory of its own with the mode 0700, or its path is not absolute")
	}
	line, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		t.Fatal("the line could not be read")
	}
	if err := walkSecrets(t, string(line), filepath.Join(dir, "secrets.json"), os.Stdout); err != nil {
		t.Fatal(err)
	}
}

func TestTheCertificateTestsLine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secrets.json")
	var out bytes.Buffer
	other := bytes.Clone(aMacKey)
	other[5]++
	one, two := base64.StdEncoding.EncodeToString(aMacKey), base64.StdEncoding.EncodeToString(other)
	line := "c1:k-1_A:" + one + ":k-2:" + two + ":sa\n"
	// Everything that stands in the window, and the last line broken in two.
	before := "Make one service account? (project my-real-project) [y/N] y\nwriter account: created\n  after 60 s: not yet (403)\nTest setup complete.\n" +
		"Copy the next line. It holds two secrets:\n"
	if err := walkSecrets(t, before+line[:30]+"\n"+line[30:]+"someone@cloudshell:~ (my-real-project)$ ", file, &out); err != nil {
		t.Fatal(err)
	}
	if want := "the block: writer account: created\nthe block:   after 60 s: not yet (403)\nthe block: Test setup complete.\nSEEN "; !strings.HasPrefix(out.String(), want) {
		t.Errorf("it begins with\n%s", out.String())
	}
	var got []struct {
		Name string
		Key  []byte
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &got); err != nil || len(got) != 2 || got[0].Name != "k-1_A" || !bytes.Equal(got[0].Key, aMacKey) || got[1].Name != "k-2" {
		t.Errorf("the file holds %+v, %v", got, err)
	}
	for _, bad := range []string{"k-1_A", "k-2", one, two, line[30:60], string(aMacKey[:8]), "my-real-project", "someone"} {
		if strings.Contains(out.String(), bad) {
			t.Errorf("it says %q:\n%s", bad, out.String())
		}
	}
	if !strings.Contains(out.String(), "takes 32 bytes as the key") || strings.Contains(out.String(), "NO ") || !strings.Contains(out.String(), "OK       the service account was given them") {
		t.Errorf("it says\n%s", out.String())
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	// The human's secrets are kept too, and it does not pass for a yes.
	out.Reset()
	if err := walkSecrets(t, strings.Replace(line, ":sa", ":you", 1), file, &out); !errors.Is(err, errNotGiven) || !strings.Contains(out.String(), "\nNO       the service account was given them.") {
		t.Errorf("for the human's: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(file); err != nil {
		t.Error("the human's secrets are not kept")
	}
	out.Reset()
	if err := walkSecrets(t, strings.Replace(line, two, one, 1), file, &out); err == nil || !strings.Contains(out.String(), "\nNO       two requests gave two secrets\n") {
		t.Errorf("for the same one twice: %v\n%s", err, out.String())
	}
	// Two pastes: the newest one counts, and when it was cut, neither does.
	newer := strings.Replace(line, "k-1_A", "k-9", 1)
	if answers, _, err := readCertificateLine(line + newer); err != nil || answers[0].KeyID != "k-9" {
		t.Errorf("of two lines it takes %v, %v", answers[0].KeyID, err)
	}
	if _, _, err := readCertificateLine(line + newer[:len(newer)-4]); err == nil {
		t.Error("it takes the older line for a newer one that was cut")
	}
	// A name that nobody expected is the answer to a question, not a bad copy.
	out.Reset()
	if err := walkSecrets(t, strings.Replace(line, "k-1_A", "k.1", 1), file, &out); err == nil ||
		!strings.Contains(out.String(), "something else") || !strings.Contains(out.String(), "\nNO       secret 1: farcast cannot read it") {
		t.Errorf("for another kind of name: %v\n%s", err, out.String())
	}
	for _, bad := range []string{"", "a1 203.0.113.1 x0address1", strings.TrimSuffix(line, ":sa\n"), strings.Replace(line, "c1:", "c2:", 1), strings.Replace(line, one, "!", 1)} {
		if err := walkSecrets(t, bad, file, io.Discard); err == nil {
			t.Errorf("it takes %q", bad)
		} else if strings.Contains(err.Error(), "k-1") {
			t.Errorf("the error repeats the line: %v", err)
		}
	}
}
