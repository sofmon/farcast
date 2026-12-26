package routes

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// CheckHostname refuses a hostname that is not in the one spelling the record
// uses: lower case, no dot at the end, and nothing in it but letters, digits
// and hyphens.
//
// The entrance compares the name a browser sends with this one, byte for byte.
// A second spelling would be a route that no visitor reaches, or one that the
// check for two equal hostnames does not see.
func CheckHostname(h string) error {
	if h == "" {
		return errors.New("the hostname is missing")
	}
	bad := func(why string) error { return fmt.Errorf("the hostname %s %s", show(h), why) }
	switch {
	case !ascii(h):
		return bad(`is written with characters outside a to z. Write it in its "xn--" spelling, ` +
			`which the company where you registered the name can tell you`)
	case strings.Contains(h, "*"):
		return bad("stands for many names. Each hostname needs a route of its own")
	case strings.ContainsAny(h, ":[]"):
		return bad("is an IP address or holds a character that no hostname has. A route needs a name")
	case strings.Contains(h, "_"):
		return bad("holds an underscore, which a website's name cannot have")
	case strings.HasSuffix(h, "."):
		return bad("ends in a dot. Write it without the dot")
	case strings.ToLower(h) != h:
		return bad("has capital letters. Write it in lower case")
	case len(h) > 253:
		return bad(fmt.Sprintf("is %d characters long, and at most 253 are allowed", len(h)))
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if !validLabel(l) {
			return bad("is not a hostname. Between the dots it has 1 to 63 letters, digits or hyphens, " +
				"with no hyphen at either end")
		}
	}
	last := labels[len(labels)-1]
	switch hex, isHex := strings.CutPrefix(last, "0x"); {
	case only(last, "0123456789"), isHex && only(hex, "0123456789abcdef"):
		// Browsers read every name that ends like this as an IPv4 address, in
		// spellings such as 127.1 and 0x7f.0x1 too.
		return bad("is an IP address, or browsers would take it for one. A route needs a name")
	case len(labels) < 2:
		return bad("is one word. A hostname that visitors can reach has a dot in it, like site.example")
	}
	return nil
}

func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// Target is an address that `farcast publish` is asked to open: the key of a
// route, and a path.
type Target struct {
	Protocol string
	Port     int
	Hostname string
	Path     string
}

// URL is the address as a visitor writes it: no port where it is the usual one,
// and no slash where it is the whole path.
func (t Target) URL() string {
	s := t.Protocol + "://" + t.Hostname
	if t.Protocol != ProtocolHTTPS || t.Port != PortHTTPS {
		s += ":" + strconv.Itoa(t.Port)
	}
	if t.Path != "/" {
		s += t.Path
	}
	return s
}

// ParseURL reads the address an operator types, "https://site.example" for
// example.
//
// It reads the text itself and does not use net/url, which accepts more than
// one spelling of a host and of a path and decodes them without a word. What is
// opened here must be what the operator reads in the question.
//
// A protocol, a port or a path that a route may have one day is a *[LaterError].
func ParseURL(s string) (Target, error) {
	named := "the address " + show(s)
	if strings.Contains(s, "@") {
		// There may be a password in front of it, and messages are kept in more
		// places than a terminal.
		named = "the address"
	}
	bad := func(why string) (Target, error) {
		return Target{}, fmt.Errorf("%s %s", named, why)
	}
	later := func(what string) (Target, error) {
		return Target{}, fmt.Errorf("%s cannot be opened: %w", named, &LaterError{What: what})
	}

	scheme, rest, ok := strings.Cut(s, "://")
	if !ok {
		return bad("is not a full one. Write it like https://site.example")
	}
	switch p := strings.ToLower(scheme); p {
	case ProtocolHTTPS:
	case "http", "tcp", "udp":
		// Before the hostname, because tcp://:5432 has none (decision 13).
		return later("the protocol " + strconv.Quote(p))
	default:
		return bad("does not begin with https://")
	}

	switch {
	case strings.Contains(rest, "?"):
		return bad("has a question mark in it. A route has a hostname, and nothing after a question mark")
	case strings.Contains(rest, "#"):
		return bad("has a # in it. A route has a hostname, and nothing after a #")
	case strings.Contains(rest, `\`):
		// Browsers read it as a slash, other programs do not.
		return bad(`has a \ in it, which not every program reads the same way`)
	}
	authority, path := rest, "/"
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		authority, path = rest[:i], rest[i:]
	}
	if strings.Contains(authority, "@") {
		return bad("has a user name or a password in it, and a public site has neither. Write it like https://site.example")
	}

	host, port := authority, PortHTTPS
	if i := strings.LastIndexByte(authority, ':'); i >= 0 && !strings.HasSuffix(authority, "]") {
		digits := authority[i+1:]
		n, err := strconv.Atoi(digits)
		if err != nil || !validPort(n) || strconv.Itoa(n) != digits {
			return bad("has a port that is not a number from 1 to 65535")
		}
		host, port = authority[:i], n
	}
	// Only plain letters are put in lower case. Unicode has letters whose lower
	// case is a plain one, the Kelvin sign for example, and they would turn one
	// name into another.
	if ascii(host) {
		host = strings.ToLower(host)
	}
	if err := CheckHostname(host); err != nil {
		if strings.Contains(s, "@") {
			// A slash in a password ends the hostname early, and the rest of
			// the message would show what stands before it.
			return bad("has a user name or a password in it, and a public site has neither. Write it like https://site.example")
		}
		return Target{}, err
	}
	if err := checkPath(path); err != nil {
		return bad(err.Error())
	}

	switch {
	case port != PortHTTPS:
		return later("the port " + strconv.Itoa(port))
	case path != "/":
		return later("the path " + show(path))
	}
	return Target{Protocol: ProtocolHTTPS, Port: port, Hostname: host, Path: path}, nil
}

// checkPath refuses a path that two programs could read differently
// (ADR 0026 decision 14), and the one place that is never a route. The error is
// the end of a sentence that begins with the address.
func checkPath(p string) error {
	switch {
	case strings.Contains(p, "%"):
		return errors.New("has a % in its path, which not every program reads the same way. Write the path without it")
	case !printable(p) || strings.ContainsAny(p, ";\"<>^`{|}"):
		return errors.New("has a character in its path that a path cannot have")
	case strings.Contains(p, "//"):
		return errors.New("has two slashes together in its path")
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == "." || seg == ".." {
			return errors.New(`has "." or ".." as a part of its path. Write the path it leads to`)
		}
	}
	if p == "/.well-known" || strings.HasPrefix(p, "/.well-known/") {
		return errors.New("has a path under /.well-known. Certificate authorities look there, so it cannot lead to an application")
	}
	return nil
}
