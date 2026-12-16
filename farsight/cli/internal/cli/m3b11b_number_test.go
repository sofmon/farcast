package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/farsight/cli/internal/storage"
)

// ADR 0024 M3b.11, builder B, test 10 (E8): the project's number every plan
// names its grants' principals by is the record's, never the provider's. No
// failure message here quotes a path, an email, a key or a drawn ID.

// m3b11bNumbered sets the project number name's record in dir holds: ""
// for none.
func m3b11bNumbered(t *testing.T, dir config.Dir, name, number string) {
	t.Helper()
	m3b10cRecordEdit(t, dir, name, func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = number })
}

// m3b11bBuildPlan is build --plan on p42 (meteringInstance, a granted
// reader) with the project number set as number, its provider fp: the
// run's error and, when it printed one, its plan.
func m3b11bBuildPlan(t *testing.T, fp *fakeProvider, number string) (plan.Bound, error) {
	t.Helper()
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p42")
	grantedReader(t, dir, "p42")
	m3b11bNumbered(t, dir, "p42", number)
	opened := 0
	c := buildPlanCmd(t, &fakeJobs{accounts: fixtureAccounts()}, &fakeBuilder{}, &opened,
		"--repo", "https://github.com/example/repo.git", "--app", "api", "--builder-image", builderDigest, "--plan")
	c.openProvider = providerOf(fp)
	env, out, _ := testEnvBoth(dir, output.ModeJSON)
	if err := c.Run(t.Context(), env, []string{"p42"}); err != nil {
		return plan.Bound{}, err
	}
	if opened != 0 {
		t.Errorf("build --plan opened the writer %d times", opened)
	}
	return decodedBound(t, printedDocument(t, out.Bytes())), nil
}

// Test 10 (E8): with no number recorded, build's push grant and storage
// deploy's bucket grant name no principal and read nothing: the plan binds
// both principals "" and both states unknown, its notice reads the number
// into PROJNUM, and the provider is asked for no number and no policy (no
// ProjectNumber call in any plan); storage deploy over a recorded bucket
// opens no bucket IAM and reads no policy under --plan with a granted
// reader, under --yes and on the summary path alike, the fake refusing an
// empty principal. A number recorded names the principals by it. A number
// of 20 digits that overflows is refused, internal, naming no number.
// --grant-bucket with no number is blocked in msgBucketGrantNoNumber's
// words, on a first deploy and on a recorded bucket, ahead of
// msgBucketGrantIncapable, with nothing opened.
func TestM3b11TheProjectNumberComesFromTheRecord(t *testing.T) {
	t.Run("build with no number", func(t *testing.T) {
		fp := &fakeProvider{}
		b, err := m3b11bBuildPlan(t, fp, "")
		if err != nil {
			t.Fatalf("build --plan: %s", m3b9dSaid(err))
		}
		g := grantAfterImage(t, b)
		if g.Principal != "" || g.SharedPrincipal != "" || g.State != plan.GrantUnknown || g.Shared != plan.GrantUnknown {
			t.Errorf("the push grant is %+v; want no principal and both states unknown", g)
		}
		if len(fp.grantCalls) != 0 {
			t.Errorf("the provider was asked %v; want nothing", fp.grantCalls)
		}
		if notice := strings.Join(noticesOf(b), "\n"); !strings.Contains(notice, "PROJNUM=$(gcloud projects describe") {
			t.Errorf("the notice does not read the number into PROJNUM:\n%s", notice)
		}
	})
	t.Run("build with a number", func(t *testing.T) {
		fp := &fakeProvider{}
		b, err := m3b11bBuildPlan(t, fp, "555000111")
		if err != nil {
			t.Fatalf("build --plan: %s", m3b9dSaid(err))
		}
		g := grantAfterImage(t, b)
		if g.Principal != uidMember(555000111, "proj-1", fixtureBuilderUID) || g.SharedPrincipal != builderSharedMember(555000111, "proj-1") {
			t.Errorf("the push grant names %q and %q; want both principals by the recorded number", g.Principal, g.SharedPrincipal)
		}
		if !slices.Equal(fp.grantCalls, []string{"RegistryGrant"}) {
			t.Errorf("the provider was asked %v; want the policy alone, never the number", fp.grantCalls)
		}
	})
	t.Run("build with a number that overflows", func(t *testing.T) {
		fp := &fakeProvider{}
		_, err := m3b11bBuildPlan(t, fp, "99999999999999999999")
		want := fmt.Sprintf(msgProjectNumberUnusable, "p42")
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindInternal {
			t.Errorf("build --plan with a number that overflows = %s; want %q, internal", m3b9dSaid(err), want)
		}
		if len(fp.grantCalls) != 0 {
			t.Errorf("the provider was asked %v", fp.grantCalls)
		}
	})

	noNumber := func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = "" }
	for _, mode := range []string{"--plan", "--yes", "the summary path"} {
		t.Run("storage deploy over a recorded bucket with no number; "+mode, func(t *testing.T) {
			r := newStorageRig(t, noNumber)
			var stdout, stderr string
			var err error
			switch mode {
			case "the summary path":
				m3b8bNoReaderRoute(t, r.dir, writeName)
				stdout, stderr, err = r.ask(t, "y\n")
			default:
				stdout, stderr, err = r.run(t, mode)
			}
			if err != nil {
				t.Fatalf("storage deploy %s: %s\n%s", mode, m3b9dSaid(err), printable(stderr))
			}
			if opened, reads, sets := r.bg.counts(); opened+reads+sets != 0 {
				t.Errorf("storage deploy %s opened the bucket IAM %d times, read its policy %d and wrote it %d; want none", mode, opened, reads, sets)
			}
			if mode == "--plan" {
				g, _ := bucketGrantOf(decodedBound(t, printedDocument(t, []byte(stdout))))
				if g.Principal != "" || g.SharedPrincipal != "" || g.State != plan.GrantUnknown || g.Shared != plan.GrantUnknown {
					t.Errorf("the bucket grant is %+v; want no principal and both states unknown", g)
				}
			}
		})
	}
	t.Run("storage deploy with a number", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = "555000111" })
		g, _ := bucketGrantOf(decodedBound(t, r.plan(t)))
		if g.Principal != uidMember(555000111, "proj-test1", fixtureKeyholderUID) || g.SharedPrincipal != keyholderSharedMember(555000111, "proj-test1") {
			t.Errorf("the bucket grant names %q and %q; want both principals by the recorded number", g.Principal, g.SharedPrincipal)
		}
	})
	t.Run("storage deploy with a number that overflows", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Identity.ProjectNumber = "99999999999999999999" })
		_, _, err := r.run(t, "--plan")
		want := fmt.Sprintf(msgProjectNumberUnusable, writeName)
		if err == nil || err.Error() != want || kindOf(classified(err)) != kindInternal {
			t.Errorf("storage deploy --plan with a number that overflows = %s; want %q, internal", m3b9dSaid(err), want)
		}
		if opened, _, _ := r.bg.counts(); opened != 0 {
			t.Errorf("opened the bucket IAM %d times", opened)
		}
	})
	for _, first := range []bool{true, false} {
		t.Run(fmt.Sprintf("--grant-bucket with no number; a first deploy %t", first), func(t *testing.T) {
			r := newStorageRig(t, func(m *config.InstanceMetadata) {
				noNumber(m)
				if first {
					m.Storage = nil
				}
			})
			r.bg.openErr = storage.ErrNoBucketGrants
			b := decodedBound(t, r.plan(t, "--grant-bucket"))
			want := fmt.Sprintf(msgBucketGrantNoNumber, writeName)
			if len(b.Blocked) != 1 || b.Blocked[0].Message != want || b.Blocked[0].Kind != kindInternal {
				t.Errorf("the plan blocks %+v; want %q alone, internal", b.Blocked, want)
			}
			if opened, _, _ := r.bg.counts(); opened != 0 {
				t.Errorf("opened the bucket IAM %d times; want none", opened)
			}
			r.wroteNothing(t)
		})
	}
}

// Test 10's unit (E8): recordedProjectNumber is 0 for a record that holds
// none, the number for one of 1 to 20 digits that is a positive int64, and
// an internal refusal naming the instance alone otherwise: zero, and one
// that overflows.
func TestM3b11RecordedProjectNumber(t *testing.T) {
	for _, row := range []struct {
		number string
		want   int64
		bad    bool
	}{
		{"", 0, false},
		{"1", 1, false},
		{"123456789012", 123456789012, false},
		{"9223372036854775807", 9223372036854775807, false},
		{"0", 0, true},
		{"00000000000000000000", 0, true},
		{"9223372036854775808", 0, true},
		{"99999999999999999999", 0, true},
	} {
		meta := &config.InstanceMetadata{Name: "atlas", Identity: &config.Identity{ProjectNumber: row.number}}
		got, err := recordedProjectNumber(meta)
		switch {
		case row.bad && (err == nil || err.Error() != fmt.Sprintf(msgProjectNumberUnusable, "atlas") || kindOf(classified(err)) != kindInternal):
			t.Errorf("recordedProjectNumber(%q) = %d, %s; want the refusal, internal", row.number, got, m3b9dSaid(err))
		case !row.bad && (err != nil || got != row.want):
			t.Errorf("recordedProjectNumber(%q) = %d, %s; want %d", row.number, got, m3b9dSaid(err), row.want)
		}
	}
	if got, err := recordedProjectNumber(&config.InstanceMetadata{Name: "atlas"}); got != 0 || err != nil {
		t.Errorf("recordedProjectNumber of a record with no identity = %d, %s; want 0", got, m3b9dSaid(err))
	}
}
