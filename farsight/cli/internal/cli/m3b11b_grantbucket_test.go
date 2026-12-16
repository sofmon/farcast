package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	dsdeploy "github.com/sofmon/farcast/datasphere/deploy"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
)

// ADR 0024 M3b.11, builder B, test 11 (E7): --grant-bucket where the
// bucket's policy is unknown to the reader is no block. No failure message
// here quotes a path, an email, a key or a drawn ID.

// Test 11 (E7): the reader, granted the bucket, reads its policy as unknown
// (N3's roles hold no getIamPolicy). storage deploy --plan --grant-bucket is
// not blocked: it binds the grant applied, both principals by the record's
// number and both states unknown, its read made as the reader alone. Its
// --confirm writes the policy once, as the writer with --confirm's consent,
// naming both principals, after the plan was read again as the reader. So
// does a terminal's yes, with the terminal's consent, and a declined grant
// writes nothing.
func TestM3b11GrantBucketUnknownToTheReaderIsNoBlock(t *testing.T) {
	r := newStorageRig(t, nil)
	r.bg.state, r.bg.shared = datasphere.GrantUnknown, datasphere.GrantUnknown
	doc := r.plan(t, "--grant-bucket")
	b := decodedBound(t, doc)
	g, ok := bucketGrantOf(b)
	if len(b.Blocked) != 0 || !ok || !g.Apply || g.State != plan.GrantUnknown || g.Shared != plan.GrantUnknown ||
		g.Principal != rigMember || g.SharedPrincipal != rigSharedMember {
		t.Fatalf("the plan blocks %+v and binds %+v; want no block, the grant applied to both principals, both states unknown", b.Blocked, g)
	}
	readAs := func(src bucketGrantSource) kindAndID { return kindAndID{src.Kind, readerOrWriter(src.Kind)} }
	if got := r.bg.sources; len(got) != 1 || readAs(got[0]) != (kindAndID{sourcePlan, "reader"}) {
		t.Fatalf("the plan opened the bucket IAM as %v; want the reader's plan read alone", got)
	}
	if _, stderr, err := r.run(t, "--grant-bucket", "--confirm", doc.Digest); err != nil {
		t.Fatalf("--confirm = %s\n%s", m3b9dSaid(err), printable(stderr))
	}
	if _, _, sets := r.bg.counts(); sets != 1 {
		t.Errorf("--confirm wrote the bucket's policy %d times; want once", sets)
	}
	got := r.bg.sources
	if len(got) != 3 || got[1].Kind != sourcePlan || got[2].Kind != sourceWriter || got[2].Consent != devicekey.ConsentConfirmed {
		t.Errorf("the bucket IAM was opened as %v; want the plan's reads, then the writer with --confirm's consent", got)
	}
	if calls := r.bg.members(); !slices.Contains(calls, "Ensure "+rigMember) {
		t.Errorf("the policy calls were %q; want an Ensure naming the keyholder's principal", calls)
	}

	// The terminal's question names every change the one write may make
	// (fix round 1, review round 1's P-1): the Ensure is handed the shared
	// principal, and removes it where the bucket grants it the roles, so
	// with both states unknown the question names that removal, if the
	// principal holds them; so it does before the keyholder's account
	// exists, naming the account for the uid principal.
	removal := ", and remove them from " + rigSharedMember + `, which every FarCast instance in project "proj-test1" shares, if it holds them?`
	for _, tc := range []struct {
		name    string
		prepare func(r *storageRig)
		want    string
	}{
		{"both states unknown", nil,
			"Grant roles/storage.objectAdmin and roles/storage.legacyBucketReader on gs://" + rigBucket + " to " + rigMember + removal},
		{"both states unknown, the keyholder's account not yet created", func(r *storageRig) { delete(r.accounts, dsdeploy.DefaultName) },
			"Grant roles/storage.objectAdmin and roles/storage.legacyBucketReader on gs://" + rigBucket + " to " + msgGrantPendingPrincipal + removal},
	} {
		for _, answer := range []string{"y", "n"} {
			r := newStorageRig(t, nil)
			if tc.prepare != nil {
				tc.prepare(r)
			}
			r.bg.state, r.bg.shared = datasphere.GrantUnknown, datasphere.GrantUnknown
			_, stderr, err := r.ask(t, "y\n"+answer+"\n", "--grant-bucket")
			if err != nil {
				t.Fatalf("%s: --grant-bucket in a terminal, answered %s = %s\n%s", tc.name, answer, m3b9dSaid(err), printable(stderr))
			}
			if got := m3b11bGrantAsked(stderr); got != tc.want {
				t.Errorf("%s: asked %q\n\nwant %q", tc.name, got, tc.want)
			}
			_, _, sets := r.bg.counts()
			switch {
			case answer == "y" && (sets != 1 || r.bg.sources[len(r.bg.sources)-1].Consent != devicekey.ConsentAnswered):
				t.Errorf("%s: a terminal's yes wrote the policy %d times, opening the bucket IAM as %v; want once, the writer with the terminal's yes", tc.name, sets, r.bg.sources)
			case answer == "y" && !slices.ContainsFunc(r.bg.calls, func(c bucketGrantCall) bool { return c.Method == "Ensure" && c.Shared == rigSharedMember }):
				t.Errorf("%s: a terminal's yes wrote the policy without the shared principal to remove: %+v", tc.name, r.bg.calls)
			case answer == "n" && sets != 0:
				t.Errorf("%s: a declined grant wrote the policy %d times", tc.name, sets)
			}
		}
	}
}

// m3b11bGrantAsked is --grant-bucket's question as stderr printed it after
// the cost's, without its prompt, or "" when none was asked.
func m3b11bGrantAsked(stderr string) string {
	for l := range strings.Lines(stderr) {
		if q, ok := strings.CutPrefix(l, "Deploy it? [y/N]: "); ok && (strings.HasPrefix(q, "Grant ") || strings.HasPrefix(q, "Remove ")) {
			q, _, _ = strings.Cut(q, " [y/N]: ")
			return q
		}
	}
	return ""
}

// kindAndID is a role source's kind and the identity it presents.
type kindAndID struct {
	kind roleSourceKind
	id   string
}

// readerOrWriter is the identity a kind presents (roleSource.Identity).
func readerOrWriter(k roleSourceKind) string {
	return string(roleSource{p: &roleSourceData{kind: k}}.Identity())
}
