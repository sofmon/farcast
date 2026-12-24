package farcast

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestStoragePrefix(t *testing.T) {
	// What the platform says, and the part of storage that follows from it.
	for secrets, want := range map[string]string{
		"app/farcast-one/web/secrets/":   "app/farcast-one/web/",
		"app/demo/api/secrets/":          "app/demo/api/",
		" app/demo/api/secrets/\n":       "app/demo/api/",
		"app/my.shop/front-end/secrets/": "app/my.shop/front-end/",
	} {
		t.Setenv(envSecretsPrefix, secrets)
		got, err := StoragePrefix()
		if err != nil || got != want {
			t.Errorf("with %s=%q, StoragePrefix() = %q, %v, want %q", envSecretsPrefix, secrets, got, err, want)
		}
		// The secrets lie directly inside it, and a key begins with it.
		if !strings.HasSuffix(got, "/") || got+SecretsSegment+"/" != strings.TrimSpace(secrets) {
			t.Errorf("%q is not the part of storage that %q lies directly inside", got, secrets)
		}
	}

	// A statement of any other shape is refused, never repaired: a prefix
	// that is one segment off would address somebody else's subtree.
	for _, secrets := range []string{
		"secrets/",                      // nothing before it
		"/secrets/",                     // the root
		"app/demo/api/secrets",          // no end
		"app/demo/api/",                 // not the secrets subtree
		"app/demo/api/secrets/more/",    // not directly inside
		"app/demo/secrets/api/secrets/", // the reserved segment twice
		"secrets/app/demo/api/secrets/", // and at the start
		"app//api/secrets/",             // not a well-formed prefix
		"app/../api/secrets/",           // one that leads upwards
		"app/demo/api/Secrets/",         // another name
	} {
		t.Setenv(envSecretsPrefix, secrets)
		got, err := StoragePrefix()
		if !errors.Is(err, ErrStorageUnavailable) || got != "" {
			t.Errorf("with %s=%q, StoragePrefix() = %q, %v, want none and ErrStorageUnavailable", envSecretsPrefix, secrets, got, err)
		}
	}

	// Outside an instance there is no storage of one's own, as Storage says
	// of its methods there.
	for _, secrets := range []string{"", "  "} {
		t.Setenv(envSecretsPrefix, secrets)
		got, err := StoragePrefix()
		if !errors.Is(err, ErrNotImplemented) || got != "" {
			t.Errorf("with %s=%q, StoragePrefix() = %q, %v, want none and ErrNotImplemented", envSecretsPrefix, secrets, got, err)
		}
		if _, stubErr := (storageStub{}).Read(context.Background(), "x"); !errors.Is(stubErr, ErrNotImplemented) {
			t.Errorf("the storage stub answers %v", stubErr)
		}
	}
}

// The prefix is the one the secrets capability reads under: what an
// application stores and what its operator gave it lie in one subtree.
func TestStoragePrefixIsWhereTheSecretsAre(t *testing.T) {
	t.Setenv(envSecretsPrefix, "app/demo/api/secrets/")
	own, err := StoragePrefix()
	if err != nil {
		t.Fatal(err)
	}
	if err := validSecretsPrefix(own + SecretsSegment + "/"); err != nil {
		t.Errorf("%q with the reserved segment is no secrets prefix: %v", own, err)
	}
	// The application's own part is not itself the secrets subtree: an
	// application writes there, and the keyholder refuses writes to secrets.
	if validSecretsPrefix(own) == nil {
		t.Errorf("%q reads as a secrets prefix", own)
	}
}
