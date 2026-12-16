package gcs

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/sofmon/farcast/datasphere"
)

// ADR 0024 M3b.11, builder A: Validate reads a 401 or a 403 on the named
// bucket as the credential's refusal, datasphere.ErrPermissionDenied, so a
// caller tells a reader whose grant is lost or still propagating apart from
// every other failure, and its words are the cloud's error's own, as they
// were before: "gcs: inspect bucket %q: " and the API error. A 404 stays
// ErrBucketNotFound and nothing else, and a 500 is neither.
func TestValidateReadsTheCredentialsRefusalAsPermissionDenied(t *testing.T) {
	for _, row := range []struct {
		name     string
		reply    func() *http.Response
		denied   bool
		notFound bool
		want     string
	}{
		{"a 403", func() *http.Response {
			return errorReply(http.StatusForbidden, "PERMISSION_DENIED", "does not have storage.buckets.get access")
		}, true, false,
			`gcs: inspect bucket "` + testBucket + `": cloud API error 403 PERMISSION_DENIED: does not have storage.buckets.get access`},
		{"a 401", func() *http.Response {
			return errorReply(http.StatusUnauthorized, "UNAUTHENTICATED", "invalid credentials")
		}, true, false,
			`gcs: inspect bucket "` + testBucket + `": cloud API error 401 UNAUTHENTICATED: invalid credentials`},
		{"a 404", func() *http.Response {
			return errorReply(http.StatusNotFound, "NOT_FOUND", "no such bucket")
		}, false, true, ""},
		{"a 400", func() *http.Response {
			return errorReply(http.StatusBadRequest, "INVALID_ARGUMENT", "bad request")
		}, false, false,
			`gcs: inspect bucket "` + testBucket + `": cloud API error 400 INVALID_ARGUMENT: bad request`},
	} {
		t.Run(row.name, func(t *testing.T) {
			p, _ := newTestProviderFunc(t, func(*http.Request) (*http.Response, error) { return row.reply(), nil })
			err := p.Validate(context.Background(), testRef())
			switch {
			case err == nil:
				t.Fatalf("Validate passed %s", row.name)
			case errors.Is(err, datasphere.ErrPermissionDenied) != row.denied:
				t.Errorf("Validate's error for %s matches ErrPermissionDenied %t; want %t: %v", row.name, !row.denied, row.denied, err)
			case errors.Is(err, datasphere.ErrBucketNotFound) != row.notFound:
				t.Errorf("Validate's error for %s matches ErrBucketNotFound %t; want %t: %v", row.name, !row.notFound, row.notFound, err)
			case row.want != "" && err.Error() != row.want:
				t.Errorf("Validate's words for %s changed\n got %q\nwant %q", row.name, err.Error(), row.want)
			}
			if row.denied && !isHTTPStatus(err, map[bool]int{true: http.StatusForbidden, false: http.StatusUnauthorized}[row.name == "a 403"]) {
				t.Errorf("Validate's error for %s no longer carries the API error: %v", row.name, err)
			}
		})
	}
}
