package cli

import (
	"bytes"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// ADR 0024 M3b.14, builder A: serviceAccountKeyJSON, the key file the
// fallback-3 tests give --google-made-key, is a key of Google's shape for the
// email it is given, which kube's parse and key checks take as they take
// install's key: the account it names is the given one, its RSA key is the
// one every key of the fixture carries, and its token endpoint and universe
// are Google's defaults. So a test that refuses a key of another account
// refuses it for its account alone. No failure message here quotes a key.
func TestServiceAccountKeyJSONIsAGoogleKeyOfTheEmail(t *testing.T) {
	emails := []string{
		"a23456789012345678901234567890@proj-test1.iam.gserviceaccount.com",
		"other-account@proj-test1.iam.gserviceaccount.com",
	}
	var keys [][]byte
	for _, email := range emails {
		cred, err := kube.ParseServiceAccountJSON(serviceAccountKeyJSON(t, email))
		if err != nil {
			t.Fatalf("a fixture key does not parse: %v", err)
		}
		if cred.Email != email {
			t.Error("a fixture key names another account than the one it was made for")
		}
		if err := kube.CheckServiceAccountKey(cred); err != nil {
			t.Errorf("a fixture key is refused by the key route: %v", err)
		}
		keys = append(keys, cred.PrivateKeyPEM)
	}
	if !bytes.Equal(keys[0], keys[1]) {
		t.Error("the fixture's keys carry different private keys; they differ by their account alone")
	}
}
