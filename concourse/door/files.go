package door

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/sitecert"
)

// files is what the door reads from its mounted folders, again and again.
// Kubernetes changes them in place, so nothing has to restart for a new
// certificate or a new rule.
//
// A file that cannot be used changes nothing: the last good one stays. A site
// must not close because something was written half.
type files struct {
	certificates, key, rules string
	log                      *slog.Logger

	// now is what the last look found.
	now atomic.Pointer[state]

	// read is os.ReadFile, but for a test that changes a file in between.
	read func(name string) ([]byte, error)

	mu      sync.Mutex // one look at a time
	rulesAt []byte     // the last rules that were read, good or not
	said    map[string]string
}

// state is never changed, only replaced.
type state struct {
	// pairs has every hostname that is public at this moment, with its
	// certificate, or nil while there is none.
	pairs map[string]*tls.Certificate
}

// open reports whether a hostname is public at this moment.
func (f *files) open(hostname string) bool {
	s := f.now.Load()
	if s == nil {
		return false
	}
	_, ok := s.pairs[hostname]
	return ok
}

// certificate is the hostname's, or nil. One whose time is over is as good as
// none: a browser would refuse it, and a door that starts now would too.
func (f *files) certificate(hostname string, now time.Time) *tls.Certificate {
	s := f.now.Load()
	if s == nil || !sitecert.Good(s.pairs[hostname], now) {
		return nil
	}
	return s.pairs[hostname]
}

// look reads the rules, and the certificates and the key too if all is set or
// the rules have changed.
func (f *files) look(now time.Time, all bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	old := f.now.Load()
	hostnames, changed := f.readRules(old)
	if !changed && !all {
		return
	}
	next := &state{pairs: make(map[string]*tls.Certificate, len(hostnames))}
	good, damaged := 0, 0
	for _, h := range hostnames {
		var before *tls.Certificate
		if old != nil {
			before = old.pairs[h]
		}
		pair, ok := f.readPair(h, before, now)
		if !ok {
			// The two files are read one after the other. When Kubernetes changes
			// them in between, they do not fit together, once.
			pair, ok = f.readPair(h, before, now)
		}
		if !ok {
			damaged++
		}
		next.pairs[h] = pair
		if sitecert.Good(pair, now) {
			good++
		}
	}
	f.now.Store(next)
	f.say("certificates", state2text(good, len(hostnames)), "hostnames", len(hostnames), "with_a_certificate", good)
	if damaged > 0 {
		f.say("damaged", "some certificates or their keys cannot be used. The one before stays until it ends", "hostnames", damaged)
	} else {
		f.say("damaged", "no certificate is damaged")
	}
	f.readKey()
}

func state2text(good, all int) string {
	switch {
	case all == 0:
		return "no hostname is public here"
	case good < all:
		return "some hostnames have no certificate yet, and their visitors are refused"
	}
	return "every hostname has its certificate"
}

// readRules returns the hostnames that are public now, and whether that is
// news.
func (f *files) readRules(old *state) (hostnames []string, changed bool) {
	raw, err := f.read(filepath.Join(f.rules, doorrules.RulesFile))
	if err != nil {
		raw = nil // when it can be read again, the same as before is news too
	}
	if err == nil && old != nil && bytes.Equal(raw, f.rulesAt) {
		return keys(old), false
	}
	f.rulesAt = raw
	var rules *doorrules.Rules
	if err == nil {
		rules, err = doorrules.Parse(raw)
	}
	if err != nil {
		f.say("rules", "the rules cannot be used, and the last good ones stay")
		return keys(old), false
	}
	f.say("rules", "the rules were read")
	for _, h := range rules.Hostnames {
		hostnames = append(hostnames, h.Hostname)
	}
	return hostnames, true
}

func keys(s *state) []string {
	if s == nil {
		return nil
	}
	out := make([]string, 0, len(s.pairs))
	for h := range s.pairs {
		out = append(out, h)
	}
	return out
}

// readPair returns the certificate for a hostname. before is the one in use. It
// stays while the new one is broken or its time has not begun. Files that are
// gone are different: then the certificate was taken away. ok is false when there
// are files and nobody can use them.
func (f *files) readPair(hostname string, before *tls.Certificate, now time.Time) (pair *tls.Certificate, ok bool) {
	names := sitecert.FilesOf(hostname)
	certificate, errC := f.read(filepath.Join(f.certificates, names.Certificate))
	key, errK := f.read(filepath.Join(f.certificates, names.Key))
	if errors.Is(errC, fs.ErrNotExist) && errors.Is(errK, fs.ErrNotExist) {
		return nil, true
	}
	pair, err := sitecert.Parse(hostname, certificate, key)
	if err != nil || !sitecert.Good(pair, now) && sitecert.Good(before, now) {
		return before, err == nil
	}
	return pair, true
}

// readKey only looks whether the door's own key is as it should be. Nothing
// uses it before there are forms, and a damaged one should be known by then.
func (f *files) readKey() {
	raw, err := f.read(filepath.Join(f.key, doorrules.KeyFile))
	if err == nil {
		_, err = doorrules.ParseKey(raw)
	}
	if err != nil {
		f.say("key", "the door's own key cannot be used. No site needs it yet")
		return
	}
	f.say("key", "the door's own key was read")
}

// say writes a line about one thing when it is not the same as last time, the
// numbers in it included.
func (f *files) say(about, text string, more ...any) {
	if f.said == nil {
		f.said = map[string]string{}
	}
	line := fmt.Sprint(append([]any{text}, more...)...)
	if f.said[about] == line {
		return
	}
	f.said[about] = line
	f.log.Info(text, more...)
}
