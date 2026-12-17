package gcs

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
)

// m3b12dCaller is the caller as Cloud Storage might name it, in mixed case.
const m3b12dCaller = "Farcast-Reader-0a1b2c3d@Proj-01.IAM.GServiceAccount.com"

// TestGoogleErrorsWithholdAccounts (ADR 0024 M3b.12, F8): Cloud Storage's
// message keeps its permission and resource words, its code and its status,
// with every account it names withheld, in any case. Through Validate, a 403
// that names the caller is still the credential's refusal, in the same
// words but the account.
func TestGoogleErrorsWithholdAccounts(t *testing.T) {
	err := parseAPIError(http.StatusForbidden, []byte(`{"error":{"code":403,"message":"`+m3b12dCaller+
		` does not have storage.objects.create access; ask OWNER@EXAMPLE.ORG","status":"PERMISSION_DENIED"}}`))
	want := "cloud API error 403 PERMISSION_DENIED: " + msgAccountWithheld + " does not have storage.objects.create access; ask " + msgAccountWithheld
	if err.Error() != want || !isHTTPStatus(err, http.StatusForbidden) {
		t.Errorf("parseAPIError = %q\nwant %q, and a 403", err, want)
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("parseAPIError keeps an account: %q", err)
	}
	if msgAccountWithheld != "(account withheld)" {
		t.Errorf("msgAccountWithheld = %q", msgAccountWithheld)
	}
	// Only an account's shape: an @ with no dotted domain is kept.
	if got := parseAPIError(http.StatusBadRequest, []byte(`{"error":{"code":400,"message":"label a@b is not a domain","status":"INVALID_ARGUMENT"}}`)); !strings.Contains(got.Error(), "label a@b is not a domain") {
		t.Errorf("parseAPIError changed what is no account: %q", got)
	}

	p, _ := newTestProviderFunc(t, func(*http.Request) (*http.Response, error) {
		return errorReply(http.StatusForbidden, "PERMISSION_DENIED", strings.ToUpper(m3b12dCaller)+" does not have storage.buckets.get access"), nil
	})
	err = p.Validate(context.Background(), testRef())
	if !errors.Is(err, datasphere.ErrPermissionDenied) || !isHTTPStatus(err, http.StatusForbidden) {
		t.Errorf("Validate = %v, want the credential's refusal, a 403", err)
	}
	if want := `gcs: inspect bucket "` + testBucket + `": cloud API error 403 PERMISSION_DENIED: ` + msgAccountWithheld +
		` does not have storage.buckets.get access`; err == nil || err.Error() != want {
		t.Errorf("Validate = %v\nwant %q", err, want)
	}
}
