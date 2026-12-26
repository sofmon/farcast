// Package reserved knows the paths where a certificate authority looks when
// somebody asks it for a certificate.
//
// An application's answer there could get it a certificate for the site's
// name, from an authority that the operator did not choose. So neither the
// visitors' entrance nor an app's door lets a request for one of them through
// (ADR 0026 decision 5).
package reserved

import (
	"path"
	"strings"
)

var paths = []string{"/.well-known/acme-challenge", "/.well-known/pki-validation"}

// Is reports whether a path is one of them or below one. p is the path after
// its percent signs were decoded. It is tidied up first, so that no spelling
// gets around the rule.
func Is(p string) bool {
	p = path.Clean("/" + p)
	for _, r := range paths {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}
