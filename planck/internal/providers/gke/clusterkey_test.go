package gke

import (
	"errors"
	"strings"
	"testing"

	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.4 (review): the cluster client takes a service-account key and
// nothing else. option.WithAuthCredentialsJSON's ServiceAccount restricts
// nothing on the gRPC path, which drops the type and loads any credential, so
// an external-account file would send a token exchange to a URL its author
// chose. clusterCredentials checks the type field itself, as the library
// reads it, and refuses before anything is dialled.
func TestTheClusterClientTakesOnlyAServiceAccountKey(t *testing.T) {
	quietGoogleEnvironment(t)
	for name, key := range map[string]string{
		"an authorized user":     `{"type":"authorized_user","client_id":"x","client_secret":"y","refresh_token":"z"}`,
		"an external account":    `{"type":"external_account","audience":"a","subject_token_type":"t","token_url":"https://127.0.0.1:1/token","credential_source":{"file":"/dev/null"}}`,
		"no type":                `{"client_email":"installer@proj.iam.gserviceaccount.com"}`,
		"a type of another case": `{"type":"Service_Account"}`,
		"not JSON":               `type: service_account`,
		"a later type wins":      `{"type":"service_account","type":"external_account"}`,
	} {
		_, err := clusterCredentials(planck.Config{Project: "proj", Credentials: []byte(key)})
		if !errors.Is(err, planck.ErrConfigCredentials) || !strings.Contains(err.Error(), "not a service-account key") {
			t.Errorf("clusterCredentials with %s = %v, want the key refused", name, err)
		}
		if _, err := dialCluster(planck.Config{Project: "proj", Credentials: []byte(key)}); err == nil {
			t.Errorf("dialCluster with %s built a client", name)
		}
	}
	opts, err := clusterCredentials(planck.Config{Project: "proj", Credentials: serviceAccountKeyJSON(t)})
	if err != nil || len(opts) != 1 {
		t.Errorf("clusterCredentials with a service-account key = %d options, %v; want 1", len(opts), err)
	}
}

// ADR 0024 M3b.4 (review): with GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB
// true the library dials its older path, which ignores a token source and
// runs as Application Default Credentials without a word. So the cluster
// client refuses a token source while the variable reads true, as the library
// reads it; a key, which both paths honour, is unaffected.
func TestATokenSourceIsRefusedWhileTheNewAuthPathIsOff(t *testing.T) {
	quietGoogleEnvironment(t)
	src := returnTokens{value: "ya29.x"}
	for _, v := range []string{"true", "1", "TRUE", "t"} {
		t.Setenv(newAuthLibDisabledEnv, v)
		if _, err := clusterCredentials(planck.Config{Project: "proj", Tokens: src}); !errors.Is(err, errNewAuthDisabled) {
			t.Errorf("with the variable %q: clusterCredentials = %v, want errNewAuthDisabled", v, err)
		}
		if _, err := dialCluster(planck.Config{Project: "proj", Tokens: src}); !errors.Is(err, errNewAuthDisabled) {
			t.Errorf("with the variable %q: dialCluster = %v, want errNewAuthDisabled", v, err)
		}
		if _, err := clusterCredentials(planck.Config{Project: "proj", Credentials: serviceAccountKeyJSON(t)}); err != nil {
			t.Errorf("with the variable %q a key is refused: %v", v, err)
		}
	}
	for _, v := range []string{"false", "0", "", "maybe"} {
		t.Setenv(newAuthLibDisabledEnv, v)
		if _, err := clusterCredentials(planck.Config{Project: "proj", Tokens: src}); err != nil {
			t.Errorf("with the variable %q: clusterCredentials = %v, want the source taken", v, err)
		}
	}
}
