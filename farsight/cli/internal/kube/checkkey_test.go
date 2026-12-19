package kube

import (
	"errors"
	"testing"
)

// TestCheckServiceAccountKeyIsTokenSourceForsKeyArm (ADR 0024 M3b.10, O1
// (c)): CheckServiceAccountKey, which install calls on --google-made-key
// (M3b.14; on --credentials before it), refuses exactly what
// TokenSourceFor's key route refuses, by sentinel and by text: each of the
// four parts, in TokenSourceFor's order, and nothing of a key of Google's
// shape, which TokenSourceFor then builds a source for, sending nothing.
// Each refusal names the part, never its value.
func TestCheckServiceAccountKeyIsTokenSourceForsKeyArm(t *testing.T) {
	if err := UnsafeEnvironment(); err != nil {
		t.Fatal("the environment names http2debug, which TokenSourceFor refuses first; the test compares nothing")
	}
	with := func(edit func(*Credential)) Credential {
		c := googleCredential(t)
		edit(&c)
		return c
	}
	for _, c := range []struct {
		name, part string // part "" is a key both accept
		cred       Credential
	}{
		{"an email outside Google", "service account", with(func(c *Credential) { c.Email = "someone@example.com" })},
		{"a default compute account", "service account", with(func(c *Credential) { c.Email = "123456789012-compute@developer.gserviceaccount.com" })},
		{"a project part that is no project ID", "service account", with(func(c *Credential) {
			c.Email = "farcast-installer@atlas-proj.example.com.iam.gserviceaccount.com"
		})},
		{"no email", "service account", with(func(c *Credential) { c.Email = "" })},
		{"no key", "private key", with(func(c *Credential) { c.PrivateKeyPEM = nil })},
		{"a key that is not one", "private key", with(func(c *Credential) { c.PrivateKeyPEM = []byte("not a key") })},
		{"another token endpoint", "token endpoint", with(func(c *Credential) { c.TokenURI = "https://oauth2.example.com/token" })},
		{"another universe", "universe", with(func(c *Credential) { c.UniverseDomain = "example.com" })},
		// Order: an email of another shape and another universe are refused
		// for the email, as TokenSourceFor refuses them.
		{"an email of another shape in another universe", "service account", with(func(c *Credential) {
			c.Email, c.UniverseDomain = "someone@example.com", "example.com"
		})},
		{"a key of Google's shape", "", googleCredential(t)},
		{"a key with Google's token_uri and universe", "", with(func(c *Credential) {
			c.TokenURI, c.UniverseDomain = GoogleTokenURL, googleUniverse
		})},
	} {
		t.Run(c.name, func(t *testing.T) {
			checked := CheckServiceAccountKey(c.cred)
			rt, built := TokenSourceFor(c.cred, ScopesStorage)
			if c.part == "" {
				if checked != nil || built != nil || rt == nil {
					t.Errorf("CheckServiceAccountKey = %v, TokenSourceFor = %v; want both to accept the key", checked, built)
				}
				return
			}
			want := "kube: the token source has no usable " + c.part + "; nothing was sent"
			if checked == nil || !errors.Is(checked, ErrCredentialInvalid) || checked.Error() != want {
				t.Errorf("CheckServiceAccountKey = %v; want ErrCredentialInvalid, %q", checked, want)
			}
			if rt != nil || built == nil || !errors.Is(built, ErrCredentialInvalid) || checked == nil || built.Error() != checked.Error() {
				t.Errorf("TokenSourceFor = %v, %v; want CheckServiceAccountKey's refusal, %v", rt != nil, built, checked)
			}
		})
	}
}
