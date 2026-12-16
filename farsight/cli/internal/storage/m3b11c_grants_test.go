package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/sofmon/farcast/datasphere"
)

// ADR 0024 M3b.11, builder C: Grants.EnsureMember, the write 'farcast reader
// grant' grants the instance's reader its read of the bucket with, proves
// the bucket's ownership labels name this instance before the policy is
// touched, as Ensure does, and hands the adapter no shared principal: a
// record edited to name another instance's bucket reaches no IAM call, and
// an empty name none at all.
func TestGrantsEnsureMemberProvesTheLabelsFirst(t *testing.T) {
	dir := newTestDir(t)
	g := &grantsProvider{fakeProvider: newFakeProvider(dir, "prod"), changed: true}
	var configs []datasphere.Config
	provider := registerProvider(t, g, &configs)
	recordInstance(t, dir, "prod", provider, ensuredBucket("farcast-prod-0badc0de", ""))
	meta, err := dir.LoadInstanceMetadata("prod")
	if err != nil {
		t.Fatal(pathless(err))
	}
	grants, err := OpenBucketGrants(meta, standInTokens{})
	if err != nil {
		t.Fatal(pathless(err))
	}
	ctx := context.Background()
	roles := []string{"r1", "r2"}

	changed, err := grants.EnsureMember(ctx, "farcast-prod-0badc0de", roles, "serviceAccount:reader")
	if err != nil || !changed {
		t.Errorf("EnsureMember = %v, %s", changed, pathless(err))
	}
	want := []string{
		"Validate farcast-prod-0badc0de prod us-central1",
		"EnsureMemberGrant farcast-prod-0badc0de r1,r2 serviceAccount:reader",
	}
	if !slices.Equal(g.log, want) {
		t.Errorf("calls:\n  %q\nwant\n  %q", g.log, want)
	}
	if len(configs) != 1 {
		t.Errorf("the provider was opened %d times; want once, by OpenBucketGrants", len(configs))
	}

	g.log = nil
	g.validateErr = fmt.Errorf("%w: labelled for another instance", datasphere.ErrNotOwned)
	if _, err := grants.EnsureMember(ctx, "farcast-other-0badc0de", roles, "serviceAccount:reader"); !errors.Is(err, datasphere.ErrNotOwned) ||
		!errors.Is(err, ErrBucketUnproven) ||
		err.Error() != `the recorded storage bucket for "prod" did not validate: datasphere: bucket is not this instance's: labelled for another instance` {
		t.Errorf("EnsureMember of another instance's bucket = %s; want the validation's refusal", pathless(err))
	}
	if want := []string{"Validate farcast-other-0badc0de prod us-central1"}; !slices.Equal(g.log, want) {
		t.Errorf("calls %q, want the validation alone", g.log)
	}

	g.log, g.validateErr = nil, nil
	if _, err := grants.EnsureMember(ctx, "", roles, "serviceAccount:reader"); err == nil {
		t.Error("EnsureMember wrote a bucket with no name")
	}
	if len(g.log) != 0 {
		t.Errorf("an empty bucket name reached %q", g.log)
	}
}
