package routes

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// originDomain keeps this digest apart from any other SHA-256 that FarCast
// makes. It, the order of the parts and the spelling of each part go into the
// labels of running Pods and into the route record. Once a site is published,
// whoever changes one of them closes it until it is published again.
const originDomain = "farcast.sofmon.com/origin/1"

// originLength is a SHA-256 in base32. In hex it would have 64 characters, and
// a label has room for 63.
const originLength = 52

const originAlphabet = "abcdefghijklmnopqrstuvwxyz234567"

var originEncoding = base32.NewEncoding(originAlphabet).WithPadding(base32.NoPadding)

// Origin is the digest that ties a route to a repository (ADR 0026 decision 3).
// Every application of one deployment has the same one, as the label
// [OriginLabel] on its Pod.
//
// The repository and the path of the manifest have one spelling each here, so
// that "https://GitHub.com/a/b.git/" is no other origin than
// "https://github.com/a/b". An empty manifest path is ./farcast, the one the
// fetch reads by default.
//
// It is not a secret. Anyone who guesses the four parts can confirm the guess.
func Origin(instance, namespace, repository, manifestPath string) (string, error) {
	switch {
	case instance == "":
		return "", errors.New("the origin of a deployment needs the name of the instance, and it is missing")
	case namespace == "":
		return "", errors.New("the origin of a deployment needs its namespace, and it is missing")
	}
	repo, err := canonicalRepository(repository)
	if err != nil {
		return "", err
	}
	manifest, err := canonicalManifest(manifestPath)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	h.Write([]byte(originDomain))
	for _, part := range []string{instance, namespace, repo, manifest} {
		// The length goes first, so no separator is needed that could occur in
		// a part, and no two lists of parts give the same bytes.
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:])
		h.Write([]byte(part))
	}
	return originEncoding.EncodeToString(h.Sum(nil)), nil
}

// SameRepository reports whether two addresses are one repository to [Origin].
// It is false when either has no plain form.
func SameRepository(a, b string) bool {
	a, errA := canonicalRepository(a)
	b, errB := canonicalRepository(b)
	return errA == nil && errB == nil && a == b
}

// ValidOrigin reports whether s has the form of an [Origin].
func ValidOrigin(s string) bool {
	return len(s) == originLength && only(s, originAlphabet)
}

// canonicalRepository is the one spelling of a repository's address that the
// origin is made of. It ignores what `farcast run` ignores when it compares two
// repositories, a credential, a slash at the end and one ".git", and the
// differences in an address that no server sees.
//
// The path stays decoded. Encoded again it would depend on the rules of this
// Go version, and the digest has to outlive that.
func canonicalRepository(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("the repository's address is missing")
	}
	u, err := url.Parse(s)
	if err != nil {
		// Neither err nor s: both hold the whole address, and a password if
		// there is one in it.
		return "", errors.New("the repository's address cannot be read. Write it like https://git.example/team/project")
	}
	u.User = nil
	named := "the repository's address " + show(u.String())
	if strings.ContainsAny(s, "@?#") {
		// A password can stand before an @, and a token behind a question mark.
		named = "the repository's address"
	}
	bad := func(why string) (string, error) { return "", errors.New(named + " " + why) }
	switch {
	case u.Scheme != "https" || u.Opaque != "":
		return bad("does not begin with https://")
	case strings.ContainsAny(s, "?#"):
		return bad("has a ? or a # in it. Write it without that and without what follows")
	}

	host, why := canonicalHost(u)
	if why != "" {
		return bad(why)
	}

	// Split before it is decoded, so an encoded slash does not pass for one.
	segments := strings.Split(strings.TrimPrefix(strings.TrimRight(u.EscapedPath(), "/"), "/"), "/")
	for i, seg := range segments {
		seg, err := url.PathUnescape(seg)
		if err != nil {
			return bad("has a % in it that stands for nothing")
		}
		if i == len(segments)-1 {
			seg = strings.TrimSuffix(seg, ".git")
		}
		switch {
		case seg == "" && len(segments) == 1:
			return bad("names a server and no repository on it")
		case seg == "":
			return bad("has two slashes together in it, or ends in /.git. Write it with single slashes and without the /.git at the end")
		case seg == "." || seg == "..":
			return bad(`has "." or ".." as a part of it. Write the address it leads to`)
		case strings.ContainsAny(seg, `/\`):
			return bad(`has a \ or an encoded slash in it, which not every server reads the same way. Write a plain slash`)
		case !plainText(seg):
			return bad("has a character in it that does not print")
		}
		segments[i] = seg
	}
	return "https://" + host + "/" + strings.Join(segments, "/"), nil
}

// canonicalHost is the host in lower case, with the port only where it is not
// 443. why is what is wrong with it, or "".
func canonicalHost(u *url.URL) (host, why string) {
	host = u.Hostname()
	if !ascii(host) {
		return "", `has a server name with characters outside a to z. Write the name in its "xn--" spelling`
	}
	// After the check: see ParseURL.
	host = strings.ToLower(host)
	switch {
	case host == "":
		return "", "does not name a server"
	case strings.Contains(host, ":"):
		return "", "has an IPv6 address, which cannot be used here. Write the server's name"
	case strings.HasSuffix(host, "."):
		return "", "has a dot at the end of its server name. Write the name without it"
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || !only(l, "abcdefghijklmnopqrstuvwxyz0123456789-_") {
			return "", "has a server name that is not correct"
		}
	}
	if last := labels[len(labels)-1]; only(last, "0123456789") && !isIPv4(host) {
		return "", "has a server name that is neither a name nor an IP address in its usual spelling"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || !validPort(n) {
			return "", "has a port that is not a number from 1 to 65535"
		}
		if n != PortHTTPS {
			host += ":" + strconv.Itoa(n)
		}
	}
	return host, ""
}

// isIPv4 reports whether s is an IPv4 address in its usual spelling. Others,
// such as 127.1, are read by some programs and not by others.
func isIPv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4()
}

// canonicalManifest is the one spelling of the manifest's path in its
// repository. The fetch puts the folder of its clone in front of whatever the
// operator typed (planck/fetch), so a slash at the beginning changes nothing
// there and nothing here.
func canonicalManifest(s string) (string, error) {
	if s == "" {
		return "farcast", nil
	}
	if !plainText(s) || strings.Contains(s, `\`) {
		return "", fmt.Errorf(`the manifest's path %s has a \ or a character in it that does not print`, show(s))
	}
	// The slash goes first. Clean would turn "/../farcast" into "/farcast", and
	// hide that it leaves the repository.
	p := path.Clean(strings.TrimLeft(s, "/"))
	switch {
	case p == ".." || strings.HasPrefix(p, "../"):
		return "", fmt.Errorf("the manifest's path %s leads out of the repository", show(s))
	case p == ".":
		return "", fmt.Errorf("the manifest's path %s names a folder and not a file", show(s))
	}
	return p, nil
}

// plainText reports whether s is UTF-8 and every character in it prints.
func plainText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}
