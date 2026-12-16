package gcs

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
)

// ADR 0024 M3b.11, builder C, test 15: EnsureMemberGrant, the grant 'farcast
// reader grant' gives the instance's reader on its bucket. It is
// EnsureGrant's read-modify-write with no shared principal: every role
// comes to hold the member, nobody is removed, every binding it does not
// change goes back byte for byte, the write carries the read's etag and is
// retried once when stale, a grant already held is not written, and its
// arguments are refused before anything is sent. Validate's 401 and 403
// reading as datasphere.ErrPermissionDenied, which the reader's probe
// retries on, is builder A's TestValidateReadsTheCredentialsRefusalAsPermissionDenied.

// readerPrincipal is the member these tests grant: the reader, as reader
// grant names it.
const readerPrincipal = "serviceAccount:farcast-reader-7c826025@farcast-test-proj.iam.gserviceaccount.com"

// readerRoles are N3's roles on the bucket.
var readerRoles = []string{"roles/storage.objectViewer", bucketReader}

func ensureMember(p *provider) (bool, error) {
	return p.EnsureMemberGrant(context.Background(), testBucket, readerRoles, readerPrincipal)
}

func TestEnsureMemberGrant(t *testing.T) {
	t.Run("it adds the member and removes no principal", func(t *testing.T) {
		p, fake := newTestProvider(t, policyReply("BwXyZ+/a=", ownerBinding,
			plain("roles/storage.objectViewer", sharedPrincipal, uidPrincipal), plain(bucketReader, sharedPrincipal), oddBinding), setReply())
		changed, err := ensureMember(p)
		if err != nil || !changed {
			t.Fatalf("EnsureMemberGrant = %v, %v; want a write that changed the policy", changed, err)
		}
		if got := methods(fake); !slices.Equal(got, []string{"GET", "PUT"}) {
			t.Fatalf("requests = %v; want a read and one write", got)
		}
		put := decodePut(t, fake.request(t, 1))
		if put.Etag != "BwXyZ+/a=" || put.Version != 3 {
			t.Errorf("the PUT carries the etag %q and version %d; want the read's and 3", put.Etag, put.Version)
		}
		got := decodeBindings(t, put.Bindings)
		if len(got) != 4 ||
			!slices.Equal(got[1].Members, []string{sharedPrincipal, uidPrincipal, readerPrincipal}) ||
			!slices.Equal(got[2].Members, []string{sharedPrincipal, readerPrincipal}) {
			t.Errorf("the PUT's bindings are %+v; want the reader added to both roles and every other member kept", got)
		}
		for i, want := range map[int]string{0: ownerBinding, 3: oddBinding} {
			if !bytes.Equal(put.Bindings[i], []byte(want)) {
				t.Errorf("binding %d changed:\n got %s\nwant %s", i, put.Bindings[i], want)
			}
		}
		if n := bytes.Count(fake.request(t, 1).body, []byte(sharedPrincipal)); n != 2 {
			t.Errorf("the PUT names the shared principal %d times; want both of its bindings kept", n)
		}
	})

	t.Run("a role it lacks gets a binding of its own", func(t *testing.T) {
		p, fake := newTestProvider(t, policyReply("e1", ownerBinding), setReply())
		if changed, err := ensureMember(p); err != nil || !changed {
			t.Fatalf("EnsureMemberGrant = %v, %v", changed, err)
		}
		got := decodeBindings(t, decodePut(t, fake.request(t, 1)).Bindings)
		if len(got) != 3 || got[1].Role != readerRoles[0] || got[2].Role != readerRoles[1] ||
			!slices.Equal(got[1].Members, []string{readerPrincipal}) || !slices.Equal(got[2].Members, []string{readerPrincipal}) ||
			got[1].Condition != nil || got[2].Condition != nil {
			t.Errorf("the PUT's bindings are %+v; want one new unconditional binding per role, in the roles' order", got)
		}
	})

	t.Run("a grant already held is not written", func(t *testing.T) {
		p, fake := newTestProvider(t, policyReply("e1", ownerBinding,
			plain(readerRoles[0], readerPrincipal), plain(readerRoles[1], "user:ops@example.com", readerPrincipal, sharedPrincipal)))
		changed, err := ensureMember(p)
		if err != nil || changed {
			t.Errorf("EnsureMemberGrant = %v, %v; want no write and no change", changed, err)
		}
		if got := methods(fake); !slices.Equal(got, []string{"GET"}) {
			t.Errorf("requests = %v; want the read alone", got)
		}
	})

	t.Run("a conditional binding never counts and is never rewritten", func(t *testing.T) {
		cond := conditioned(readerRoles[0], readerPrincipal)
		p, fake := newTestProvider(t, policyReply("e1", cond, plain(readerRoles[1], readerPrincipal)), setReply())
		if changed, err := ensureMember(p); err != nil || !changed {
			t.Fatalf("EnsureMemberGrant = %v, %v; want a write", changed, err)
		}
		put := decodePut(t, fake.request(t, 1))
		if !bytes.Equal(put.Bindings[0], []byte(cond)) || !bytes.Equal(put.Bindings[1], []byte(plain(readerRoles[1], readerPrincipal))) {
			t.Errorf("a binding the write did not mean to change changed:\n%s", fake.request(t, 1).body)
		}
		got := decodeBindings(t, put.Bindings)
		if len(got) != 3 || got[2].Role != readerRoles[0] || got[2].Condition != nil || !slices.Equal(got[2].Members, []string{readerPrincipal}) {
			t.Errorf("the PUT's bindings are %+v; want a new unconditional binding for the conditioned role", got)
		}
	})

	t.Run("an empty member in a binding is kept as no shared principal matches it", func(t *testing.T) {
		odd := plain(readerRoles[0], "", "user:ops@example.com")
		p, fake := newTestProvider(t, policyReply("e1", odd), setReply())
		if changed, err := ensureMember(p); err != nil || !changed {
			t.Fatalf("EnsureMemberGrant = %v, %v", changed, err)
		}
		got := decodeBindings(t, decodePut(t, fake.request(t, 1)).Bindings)
		if len(got) != 2 || !slices.Equal(got[0].Members, []string{"", "user:ops@example.com", readerPrincipal}) {
			t.Errorf("the PUT's bindings are %+v; want the empty member kept and the reader added", got)
		}
		held, sharedRoles := observeGrant([]policyBinding{{role: readerRoles[0], members: []string{""}}}, readerRoles[:1], readerPrincipal, "")
		if held || sharedRoles != nil {
			t.Errorf("observeGrant with no shared principal = %v, %q; want not held and no shared role", held, sharedRoles)
		}
	})

	t.Run("a stale write is read and written once more", func(t *testing.T) {
		p, fake := newTestProvider(t, policyReply("e1", ownerBinding), errorReply(http.StatusPreconditionFailed, "FAILED_PRECONDITION", "etag mismatch"),
			policyReply("e2", ownerBinding, plain("roles/storage.objectAdmin", sharedPrincipal)), setReply())
		changed, err := ensureMember(p)
		if err != nil || !changed {
			t.Fatalf("EnsureMemberGrant = %v, %v; want the second write to land", changed, err)
		}
		if got := methods(fake); !slices.Equal(got, []string{"GET", "PUT", "GET", "PUT"}) {
			t.Fatalf("requests = %v; want read, write, read, write", got)
		}
		second := decodePut(t, fake.request(t, 3))
		if second.Etag != "e2" || !bytes.Contains(fake.request(t, 3).body, []byte(sharedPrincipal)) {
			t.Errorf("the second write is not built from the fresh read, or lost a principal:\n%s", fake.request(t, 3).body)
		}
	})

	t.Run("a refused write is the credential's", func(t *testing.T) {
		p, _ := newTestProvider(t, policyReply("e1", ownerBinding), errorReply(http.StatusForbidden, "PERMISSION_DENIED", "no setIamPolicy"))
		if changed, err := ensureMember(p); changed || !errors.Is(err, datasphere.ErrPermissionDenied) {
			t.Errorf("EnsureMemberGrant = %v, %v; want ErrPermissionDenied", changed, err)
		}
	})

	for _, row := range []struct {
		name, bucket, member string
		roles                []string
		want                 string
	}{
		{"no bucket", "", readerPrincipal, readerRoles, "needs the bucket's name"},
		{"no role", testBucket, readerPrincipal, nil, "at least one role"},
		{"an empty role", testBucket, readerPrincipal, []string{readerRoles[0], ""}, "distinct and named"},
		{"a role twice", testBucket, readerPrincipal, []string{readerRoles[0], readerRoles[0]}, "distinct and named"},
		{"no member", testBucket, "", readerRoles, "needs its member"},
	} {
		t.Run("refused before anything is sent "+row.name, func(t *testing.T) {
			p, fake := newTestProvider(t)
			changed, err := p.EnsureMemberGrant(context.Background(), row.bucket, row.roles, row.member)
			if err == nil || changed || !strings.Contains(err.Error(), row.want) {
				t.Errorf("EnsureMemberGrant = %v, %v; want a refusal naming %q", changed, err, row.want)
			}
			if got := methods(fake); len(got) != 0 {
				t.Errorf("a refused grant sent %v", got)
			}
		})
	}
}
