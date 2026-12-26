package reserved

import "testing"

func TestIs(t *testing.T) {
	for p, want := range map[string]bool{
		"/.well-known/acme-challenge":                 true,
		"/.well-known/acme-challenge/":                true,
		"/.well-known/acme-challenge/token":           true,
		"/.well-known/pki-validation/file.txt":        true,
		"//.well-known/acme-challenge/x":              true,
		"/a/../.well-known/./acme-challenge/x":        true,
		"/../../.well-known//acme-challenge/x":        true,
		".well-known/acme-challenge/x":                true,
		"":                                            false,
		"/":                                           false,
		"/.well-known":                                false,
		"/.well-known/security.txt":                   false,
		"/.well-known/acme-challenges":                false,
		"/a/.well-known/acme-challenge/x":             false,
		"/.well-known/acme-challenge/../security.txt": false,
	} {
		if Is(p) != want {
			t.Errorf("%q is reserved: %v", p, !want)
		}
	}
}
