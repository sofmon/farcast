package door

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/sitecert"
	"github.com/sofmon/farcast/concourse/sitecert/sitecerttest"
)

// TestADoorWithoutACertificate starts as a new application's door does.
func TestADoorWithoutACertificate(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	names := sitecert.FilesOf(site)
	for _, name := range []string{names.Certificate, names.Key} {
		if err := os.Remove(filepath.Join(h.files.certificates, name)); err != nil {
			t.Fatal(err)
		}
	}
	h.open(t)
	browser := h.visitor(t, 1)
	if resp, err := browser.Get("https://" + site); err == nil {
		t.Errorf("a visitor got %d without a certificate", resp.StatusCode)
	}
	h.authority.Write(t, h.files.certificates, site)
	h.files.look(time.Now(), true)
	resp, err := browser.Get("https://" + site)
	if err != nil {
		t.Fatalf("after the certificate came, with nothing restarted: %v", err)
	}
	_ = body(t, resp)
	if s := h.log.String(); !strings.Contains(s, "some hostnames have no certificate yet") || !strings.Contains(s, "every hostname has its certificate") {
		t.Errorf("the log says\n%s", s)
	}
}

func TestWhichCertificateIsShown(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	now := time.Now()
	h.files.look(now, true)
	first := h.files.certificate(site, now)
	if first == nil {
		t.Fatal("no certificate")
	}
	dir := h.files.certificates
	look := func() string {
		h.files.look(now, true)
		switch c := h.files.certificate(site, now); {
		case c == nil:
			return "none"
		case c.Leaf.Equal(first.Leaf):
			return "the first"
		}
		return "the new one"
	}

	// What must not take the place of a good one.
	c, k := h.authority.Issue(t, site, now.Add(-time.Hour), now.Add(time.Hour))
	sitecerttest.Put(t, dir, site, c, []byte("rubbish"))
	if got := look(); got != "the first" {
		t.Errorf("with a broken key it shows %s", got)
	}
	sitecerttest.Put(t, dir, site, c[:len(c)-9], k)
	if got := look(); got != "the first" {
		t.Errorf("with a broken certificate it shows %s", got)
	}
	c2, _ := h.authority.Issue(t, site, now.Add(-time.Hour), now.Add(time.Hour))
	sitecerttest.Put(t, dir, site, c2, k)
	if got := look(); got != "the first" {
		t.Errorf("with a key of another certificate it shows %s", got)
	}
	early, earlyKey := h.authority.Issue(t, site, now.Add(time.Hour), now.Add(2*time.Hour))
	sitecerttest.Put(t, dir, site, early, earlyKey)
	if got := look(); got != "the first" {
		t.Errorf("with one whose time has not begun it shows %s", got)
	}
	over, overKey := h.authority.Issue(t, site, now.Add(-2*time.Hour), now.Add(-time.Hour))
	sitecerttest.Put(t, dir, site, over, overKey)
	if got := look(); got != "the first" {
		t.Errorf("with one whose time is over it shows %s", got)
	}
	if err := os.Remove(filepath.Join(dir, sitecert.FilesOf(site).Key)); err != nil {
		t.Fatal(err)
	}
	if got := look(); got != "the first" {
		t.Errorf("with half a pair it shows %s", got)
	}

	sitecerttest.Put(t, dir, site, c, k)
	if got := look(); got != "the new one" {
		t.Errorf("with a good one it shows %s", got)
	}
	// Two hours later both are over. A door that has been running shows no more
	// than one that starts now.
	if c := h.files.certificate(site, now.Add(2*time.Hour)); c != nil {
		t.Error("a certificate whose time is over is still shown")
	}
	for _, name := range []string{sitecert.FilesOf(site).Key, sitecert.FilesOf(site).Certificate} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if got := look(); got != "none" {
		t.Errorf("after it was taken away it shows %s", got)
	}
	if !h.files.open(site) || h.files.certificate(other, now) == nil {
		t.Error("the other hostname, or the rule, went with it")
	}
}

// news returns the lines that the log has got since last time.
func (h *house) news() func() []string {
	seen := 0
	return func() (lines []string) {
		all := h.log.String()
		for line := range strings.Lines(all[seen:]) {
			_, line, _ = strings.Cut(strings.TrimSpace(line), "msg=")
			lines = append(lines, line)
		}
		seen = len(all)
		return lines
	}
}

// TestWhatTheLogSaysAboutFiles: a line for each change, once, and with a number
// that is right.
func TestWhatTheLogSaysAboutFiles(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	news := h.news()
	now := time.Now()
	look := func(what string, all bool, want ...string) {
		t.Helper()
		h.files.look(now, all)
		h.files.look(now, all)
		if got := news(); !slices.Equal(got, want) {
			t.Errorf("%s: the log says\n%s\nwant\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	const bad = `"some certificates or their keys cannot be used. The one before stays until it ends" hostnames=`

	names := sitecert.FilesOf(site)
	whole, err := os.ReadFile(filepath.Join(h.files.certificates, names.Certificate))
	if err != nil {
		t.Fatal(err)
	}
	// The door starts, and one certificate is damaged.
	put(t, filepath.Join(h.files.certificates, names.Certificate), whole[:len(whole)-9])
	look("at the start", true,
		`"the rules were read"`,
		`"some hostnames have no certificate yet, and their visitors are refused" hostnames=2 with_a_certificate=1`,
		bad+"1", `"the door's own key was read"`)
	put(t, filepath.Join(h.files.certificates, names.Certificate), whole)
	look("it is whole again", true,
		`"every hostname has its certificate" hostnames=2 with_a_certificate=2`, `"no certificate is damaged"`)

	// Damaged while it is in use: visitors do not notice, so the log must say it.
	put(t, filepath.Join(h.files.certificates, names.Certificate), whole[:len(whole)-9])
	look("damaged", true, bad+"1")
	otherNames := sitecert.FilesOf(other)
	put(t, filepath.Join(h.files.certificates, otherNames.Key), []byte("rubbish"))
	look("both damaged", true, bad+"2")
	if err := os.Remove(filepath.Join(h.files.certificates, names.Certificate)); err != nil {
		t.Fatal(err)
	}
	look("half a pair", true)
	if err := os.Remove(filepath.Join(h.files.certificates, names.Key)); err != nil {
		t.Fatal(err)
	}
	look("taken away", true, `"some hostnames have no certificate yet, and their visitors are refused" hostnames=2 with_a_certificate=1`, bad+"1")

	// The rules go, come back, and go.
	rules := filepath.Join(h.files.rules, doorrules.RulesFile)
	good, err := os.ReadFile(rules)
	if err != nil {
		t.Fatal(err)
	}
	const gone = `"the rules cannot be used, and the last good ones stay"`
	for range 2 {
		if err := os.Remove(rules); err != nil {
			t.Fatal(err)
		}
		look("the rules are gone", false, gone)
		put(t, rules, good)
		look("the rules are back", false, `"the rules were read"`)
	}
	put(t, rules, []byte("{"))
	look("the rules are broken", false, gone)
	put(t, rules, good)
	look("the rules are back", false, `"the rules were read"`)
	// The file opens, and then it cannot be read.
	h.files.read = func(name string) ([]byte, error) {
		if name == rules {
			return []byte{}, errors.New("input/output error")
		}
		return os.ReadFile(name)
	}
	look("the rules cannot be read", false, gone)
	h.files.read = os.ReadFile
	look("they can be read again", false, `"the rules were read"`)

	// Kubernetes changes both files of a pair between one and the other.
	h.authority.Write(t, h.files.certificates, site)
	look("whole once more", true, `"every hostname has its certificate" hostnames=2 with_a_certificate=2`)
	h.files.read = func(name string) ([]byte, error) {
		raw, err := os.ReadFile(name)
		if name == filepath.Join(h.files.certificates, names.Certificate) {
			h.files.read = os.ReadFile
			h.authority.Write(t, h.files.certificates, site)
		}
		return raw, err
	}
	h.files.look(now, true)
	if got := news(); len(got) != 0 {
		t.Errorf("a pair that was changed in between: %q", got)
	}
}

func TestRulesThatCannotBeUsed(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	name := filepath.Join(h.files.rules, doorrules.RulesFile)
	good, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}

	// A door that starts with broken rules serves nobody.
	put(t, name, []byte("{"))
	h.files.look(time.Now(), true)
	if h.files.open(site) {
		t.Error("a hostname is open without rules")
	}
	put(t, name, good)
	h.files.look(time.Now(), false)
	if !h.files.open(site) || h.files.certificate(site, time.Now()) == nil {
		t.Error("the rules came, and the hostname is not open")
	}

	// One that runs keeps what it has.
	for what, text := range map[string]string{
		"nothing":       "",
		"half":          string(good[:len(good)/2]),
		"a later one":   strings.Replace(string(good), `"version": 1`, `"version": 2`, 1),
		"a form":        strings.Replace(string(good), `"kind": "pages"`, `"kind": "form"`, 1),
		"a field twice": strings.Replace(string(good), `"version": 1,`, `"version": 1, "version": 1,`, 1),
	} {
		put(t, name, []byte(text))
		h.files.look(time.Now(), false)
		h.files.look(time.Now(), true)
		if !h.files.open(site) || !h.files.open(other) || h.files.certificate(site, time.Now()) == nil {
			t.Errorf("%s: the site was closed", what)
		}
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	h.files.look(time.Now(), false)
	if !h.files.open(site) {
		t.Error("the file is gone, and the site was closed")
	}
	if s := h.log.String(); strings.Count(s, "the rules cannot be used") > 2 || strings.Contains(s, site) {
		t.Errorf("the log says\n%s", s)
	}
}

func TestTheDoorsOwnKey(t *testing.T) {
	h := build(t, http.NotFoundHandler())
	h.files.look(time.Now(), true)
	put(t, filepath.Join(h.files.key, doorrules.KeyFile), []byte("-----BEGIN secret-----"))
	h.files.look(time.Now(), true)
	h.files.look(time.Now(), true)
	s := h.log.String()
	if strings.Count(s, "the door's own key was read") != 1 || strings.Count(s, "the door's own key cannot be used") != 1 ||
		strings.Contains(s, "secret") {
		t.Errorf("the log says\n%s", s)
	}
}
