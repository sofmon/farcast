package gke

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, builder C, test 14: the instance's reader's access to
// its registry (planck.RegistryReaderAccess). GrantRegistryRole is the one
// grant 'farcast reader grant' makes on the repository, as the writer: an
// unconditional binding of the role for a service account, written only
// when the policy does not hold it yet, every other binding kept, the
// read's etag carried. RegistryReadable is the reader's probe: one read of
// the repository, a 401 or a 403 the credential's answer. EnsureRegistry
// grants the reader nothing.

// readerMember is the reader these tests grant, as reader grant names it.
const readerMember = "serviceAccount:farcast-reader-7c826025@proj.iam.gserviceaccount.com"

const readerRole = "roles/artifactregistry.reader"

func TestRegistryReaderAccess(t *testing.T) {
	conditioned := &iamCondition{Title: "until", Expression: "request.time < timestamp('2030-01-01T00:00:00Z')"}

	t.Run("an empty policy gains one unconditional binding", func(t *testing.T) {
		api := &fakeRegistryClient{policy: iamPolicy{Etag: "e1", Version: 3}}
		p := newTestRegistryProvider(api)
		changed, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "demo"}, readerRole, readerMember)
		if err != nil || !changed {
			t.Fatalf("GrantRegistryRole = %v, %v; want a write", changed, err)
		}
		want := iamPolicy{Etag: "e1", Version: 3, Bindings: []iamBinding{{Role: readerRole, Members: []string{readerMember}}}}
		if len(api.setPolicies) != 1 || !reflect.DeepEqual(api.setPolicies[0], want) {
			t.Errorf("the policies written are %+v; want one, %+v, carrying the read's etag", api.setPolicies, want)
		}
		if wantRefs := []planck.RegistryRef{{Name: "farcast-demo", Location: "us-central1"}}; !slices.Equal(api.policyRefs, wantRefs) {
			t.Errorf("the policy reads are %+v; want %+v, the repository as DeleteRegistry resolves it", api.policyRefs, wantRefs)
		}
	})

	t.Run("a grant already held is not written", func(t *testing.T) {
		api := &fakeRegistryClient{policy: iamPolicy{Etag: "e1", Version: 3, Bindings: []iamBinding{
			{Role: readerRole, Members: []string{"user:ops@example.com", readerMember}},
		}}}
		p := newTestRegistryProvider(api)
		changed, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "farcast-demo", Location: "europe-west1"}, readerRole, readerMember)
		if err != nil || changed {
			t.Fatalf("GrantRegistryRole = %v, %v; want no write and no error", changed, err)
		}
		if len(api.setPolicies) != 0 {
			t.Errorf("a grant already held wrote %d policies", len(api.setPolicies))
		}
		if wantRefs := []planck.RegistryRef{{Name: "farcast-demo", Location: "europe-west1"}}; !slices.Equal(api.policyRefs, wantRefs) {
			t.Errorf("the policy reads are %+v; want %+v", api.policyRefs, wantRefs)
		}
	})

	t.Run("every other binding is kept and a conditional one never counts", func(t *testing.T) {
		before := iamPolicy{Etag: "e2", Version: 3, Bindings: []iamBinding{
			{Role: pullRole, Members: []string{readerMember}, Condition: conditioned},
			{Role: writerRole, Members: []string{uidMember}},
			{Role: readerRole, Members: []string{"user:auditor@example.com"}},
		}}
		api := &fakeRegistryClient{policy: before}
		p := newTestRegistryProvider(api)
		if changed, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "demo"}, readerRole, readerMember); err != nil || !changed {
			t.Fatalf("GrantRegistryRole = %v, %v; want a write", changed, err)
		}
		want := iamPolicy{Etag: "e2", Version: 3, Bindings: []iamBinding{
			{Role: pullRole, Members: []string{readerMember}, Condition: conditioned},
			{Role: writerRole, Members: []string{uidMember}},
			{Role: readerRole, Members: []string{"user:auditor@example.com", readerMember}},
		}}
		if len(api.setPolicies) != 1 || !reflect.DeepEqual(api.setPolicies[0], want) {
			t.Errorf("the policy written is %+v; want the read one with the reader added to the unconditional binding alone, %+v", api.setPolicies, want)
		}
	})

	for _, row := range []struct {
		name, repo, role, member string
	}{
		{"no repository", "", readerRole, readerMember},
		{"no role", "demo", "", readerMember},
		{"no member", "demo", readerRole, ""},
		{"a member with no account", "demo", readerRole, "serviceAccount:"},
		{"a user", "demo", readerRole, "user:ops@example.com"},
		{"a workload principal", "demo", readerRole, uidMember},
		{"a group", "demo", readerRole, "group:readers@example.com"},
	} {
		t.Run("refused before anything is sent "+row.name, func(t *testing.T) {
			api := &fakeRegistryClient{}
			p := newTestRegistryProvider(api)
			changed, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: row.repo}, row.role, row.member)
			if err == nil || changed {
				t.Errorf("GrantRegistryRole = %v, %v; want a refusal", changed, err)
			}
			if len(api.policyRefs)+len(api.setPolicies) != 0 {
				t.Errorf("a refused grant read %d policies and wrote %d", len(api.policyRefs), len(api.setPolicies))
			}
		})
	}

	t.Run("a refused read or write names the repository", func(t *testing.T) {
		readErr := &apiError{Code: http.StatusForbidden, Status: "PERMISSION_DENIED", Message: "no"}
		api := &fakeRegistryClient{policyErr: readErr}
		p := newTestRegistryProvider(api)
		if _, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "demo"}, readerRole, readerMember); err == nil ||
			!errors.Is(err, readErr) || !strings.Contains(err.Error(), `"farcast-demo"`) {
			t.Errorf("a refused read = %v; want it, naming the repository", err)
		}
		writeErr := &apiError{Code: http.StatusConflict, Status: "ABORTED", Message: "etag"}
		api = &fakeRegistryClient{setErr: writeErr}
		p = newTestRegistryProvider(api)
		if _, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "demo"}, readerRole, readerMember); err == nil ||
			!errors.Is(err, writeErr) || !strings.Contains(err.Error(), "grant "+readerRole+` on repository "farcast-demo"`) {
			t.Errorf("a refused write = %v; want it, naming the role and the repository", err)
		}
	})

	t.Run("the wire carries the read's etag and version 3", func(t *testing.T) {
		c, seen := newWireClient(t,
			jsonReply(http.StatusOK, `{"version":3,"etag":"BwXy","bindings":[{"role":"roles/x","members":["user:a@example.com"]}]}`),
			jsonReply(http.StatusOK, `{}`),
		)
		p := newTestRegistryProvider(c)
		if changed, err := p.GrantRegistryRole(context.Background(), planck.RegistryRef{Name: "demo"}, readerRole, readerMember); err != nil || !changed {
			t.Fatalf("GrantRegistryRole = %v, %v", changed, err)
		}
		if len(*seen) != 2 || (*seen)[0].method != http.MethodGet || (*seen)[1].method != http.MethodPost ||
			!strings.HasSuffix((*seen)[1].url, "/repositories/farcast-demo:setIamPolicy") {
			t.Fatalf("requests = %+v; want the policy's GET, then its setIamPolicy", *seen)
		}
		var envelope setPolicyRequest
		if err := json.Unmarshal([]byte((*seen)[1].body), &envelope); err != nil {
			t.Fatal(err)
		}
		got := fromWirePolicy(envelope.Policy)
		want := iamPolicy{Etag: "BwXy", Version: 3, Bindings: []iamBinding{
			{Role: "roles/x", Members: []string{"user:a@example.com"}},
			{Role: readerRole, Members: []string{readerMember}},
		}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("the policy sent is %+v; want %+v", got, want)
		}
	})

	t.Run("RegistryReadable", func(t *testing.T) {
		for _, row := range []struct {
			name    string
			repo    *repositoryResource
			err     error
			refused bool
			ok      bool
			want    string
		}{
			{"a repository the credential reads", &repositoryResource{Format: repositoryFormat}, nil, false, true, ""},
			{"a 403", nil, &apiError{Code: http.StatusForbidden, Status: "PERMISSION_DENIED", Message: "no"}, true, false,
				`gke: read the repository "farcast-demo" in us-central1: `},
			{"a 401", nil, &apiError{Code: http.StatusUnauthorized, Status: "UNAUTHENTICATED", Message: "no"}, true, false,
				`gke: read the repository "farcast-demo" in us-central1: `},
			{"a repository that is not there", nil, nil, false, false, `gke: the repository "farcast-demo" in us-central1 does not exist`},
			{"a server failure", nil, &apiError{Code: http.StatusInternalServerError, Message: "boom"}, false, false,
				`gke: read the repository "farcast-demo" in us-central1: `},
		} {
			t.Run(row.name, func(t *testing.T) {
				api := &fakeRegistryClient{repo: row.repo, repoErr: row.err}
				p := newTestRegistryProvider(api)
				err := p.RegistryReadable(context.Background(), planck.RegistryRef{Name: "demo"})
				switch {
				case row.ok && err != nil:
					t.Fatalf("RegistryReadable = %v; want nil", err)
				case !row.ok && err == nil:
					t.Fatal("RegistryReadable passed; want an error")
				case !row.ok && errors.Is(err, planck.ErrRegistryRefused) != row.refused:
					t.Errorf("RegistryReadable's error matches ErrRegistryRefused %t; want %t: %v", !row.refused, row.refused, err)
				case !row.ok && !strings.HasPrefix(err.Error(), row.want):
					t.Errorf("RegistryReadable = %q; want it to begin %q", err, row.want)
				case row.err != nil && !errors.Is(err, row.err):
					t.Errorf("RegistryReadable = %v; want it to wrap the API's error", err)
				}
				if want := []planck.RegistryRef{{Name: "farcast-demo", Location: "us-central1"}}; !slices.Equal(api.repoRefs, want) {
					t.Errorf("the reads are %+v; want one, %+v", api.repoRefs, want)
				}
				if len(api.setPolicies)+len(api.policyRefs) != 0 || api.created != nil || len(api.deleted) != 0 {
					t.Error("RegistryReadable read a policy or wrote")
				}
			})
		}
		t.Run("no repository is refused before anything is sent", func(t *testing.T) {
			api := &fakeRegistryClient{}
			if err := newTestRegistryProvider(api).RegistryReadable(context.Background(), planck.RegistryRef{}); err == nil || len(api.repoRefs) != 0 {
				t.Errorf("RegistryReadable with no name = %v after %d reads; want a refusal and none", err, len(api.repoRefs))
			}
		})
		t.Run("a 403 on the wire", func(t *testing.T) {
			c, seen := newWireClient(t, jsonReply(http.StatusForbidden, `{"error":{"code":403,"status":"PERMISSION_DENIED","message":"no"}}`))
			err := newTestRegistryProvider(c).RegistryReadable(context.Background(), planck.RegistryRef{Name: "demo", Location: "europe-west4"})
			if !errors.Is(err, planck.ErrRegistryRefused) {
				t.Errorf("RegistryReadable on a 403 = %v; want ErrRegistryRefused", err)
			}
			if len(*seen) != 1 || (*seen)[0].method != http.MethodGet ||
				!strings.HasSuffix((*seen)[0].url, "/locations/europe-west4/repositories/farcast-demo") {
				t.Errorf("requests = %+v; want one GET of the repository", *seen)
			}
		})
	})

	t.Run("EnsureRegistry grants the reader nothing", func(t *testing.T) {
		api := &fakeRegistryClient{policy: iamPolicy{Etag: "e", Version: 3}}
		p := newTestRegistryProvider(api)
		if _, err := p.EnsureRegistry(context.Background(), planck.RegistrySpec{Name: "demo", NodeServiceAccount: testNodeAccount}); err != nil {
			t.Fatalf("EnsureRegistry: %v", err)
		}
		noProjectLookup(t, api)
		if len(api.repoRefs) != 0 {
			t.Errorf("EnsureRegistry read the repository %d times as RegistryReadable does", len(api.repoRefs))
		}
		for _, pol := range api.setPolicies {
			for _, b := range pol.Bindings {
				for _, m := range b.Members {
					if m != testNodeMember {
						t.Errorf("EnsureRegistry bound %s to %s; want the nodes' account alone", m, b.Role)
					}
				}
			}
		}
	})
}
