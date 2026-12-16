package cli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/components"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/image"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// ADR 0024 M3b.11, builder B, test 7 (E4): a plan whose reader may not read
// the instance's registry reads nothing there (unread), says so in its
// notice with the reader's remedy, keeps a recorded build as recorded and
// pushes the image this farcast carries; the writer looks them up after
// consent (verifyUnread). No failure message here quotes a path, an email,
// a key or a drawn ID.

// m3b11bReaderNotVerified is a rigEdit recording the instance's reader on
// the uploaded-key route, its key uploaded and on this machine, and not yet
// verified by 'reader grant': it may not read the registry.
func m3b11bReaderNotVerified(t *testing.T, dir config.Dir, meta *config.InstanceMetadata) {
	t.Helper()
	meta.Reader = &config.Reader{Email: readerEmail(meta.Name, meta.Project), KeyID: readerTestKeyID}
	if err := dir.SaveReaderKey(meta.Name, []byte("not read"), []byte("not read")); err != nil {
		stepFailed(t, "dir.SaveReaderKey", err)
	}
}

// m3b11bNoReader is a rigEdit recording no reader: the reader's route is
// uploaded_key, and no reader is recorded on it.
func m3b11bNoReader(_ *testing.T, _ config.Dir, meta *config.InstanceMetadata) { meta.Reader = nil }

// m3b11bCountOpens is a configure that counts the provider's opens into n.
func m3b11bCountOpens(n *int) func(d *fatlineDeployer) {
	return func(d *fatlineDeployer) {
		open := d.openProvider
		d.openProvider = func(m *config.InstanceMetadata, src roleSource) (planck.Provider, error) {
			*n++
			return open(m, src)
		}
	}
}

// m3b11bUnreadNotice is msgRegistryUnread for meta in state, with remedy.
func m3b11bUnreadNotice(meta *config.InstanceMetadata, state, remedy string) string {
	return fmt.Sprintf(msgRegistryUnread, meta.Name, registryPrefix(meta), state) + fmt.Sprintf(msgRegistryUnreadRemedy, remedy)
}

// m3b11bImageActions is each image fact's component and action, in order.
func m3b11bImageActions(b plan.Bound) []string {
	var out []string
	for _, f := range b.Facts {
		if img, ok := f.(plan.ImageFact); ok {
			out = append(out, img.Component+" "+img.Action)
		}
	}
	return out
}

// Test 7 (E4): unread plans.
//   - connect --plan, the reader recorded and not verified: no provider is
//     opened and nothing looked up; the plan's notice is msgRegistryUnread
//     naming the state and grantRemedy's remedy; FatLine's and Shrike's
//     carried images are pushed.
//   - redeploy --plan, no reader recorded: the notice names readerRemedy's
//     'reader init' remedy.
//   - kernel deploy --plan, the reader verified and the record not showing
//     it granted the registry: unread, "granted, but not on" the prefix,
//     with grantRemedy's remedy, and no provider opened.
//   - --confirm of an unread plan's digest recomputes it to the same digest
//     and, after the ensure, the writer looks up what the plan could not: a
//     kept operator build that is gone is refused plan_changed, naming
//     --source and --embedded, nothing pushed or deployed; a kept
//     development build that is gone likewise, naming --source alone and not
//     built again; a version tag that holds a foreign image is warned of,
//     and pushed over.
func TestM3b11UnreadPlans(t *testing.T) {
	t.Run("connect --plan with the reader not verified", func(t *testing.T) {
		r := newConnectRig(t, m3b11bReaderNotVerified)
		opened := 0
		r.configure = m3b11bCountOpens(&opened)
		b := decodedBound(t, r.plan(t))
		meta := r.meta(t)
		want := m3b11bUnreadNotice(meta, "not granted", grantRemedy(meta))
		if !slices.Contains(noticesOf(b), want) {
			t.Errorf("the plan's notices are %q; want %q among them", noticesOf(b), want)
		}
		if got := m3b11bImageActions(b); !slices.Equal(got, []string{"fatline " + plan.ImagePush, "shrike " + plan.ImagePush}) {
			t.Errorf("the plan's images are %q; want both carried images pushed", got)
		}
		if opened != 0 || len(r.fb.resolved) != 0 {
			t.Errorf("an unread plan opened the provider %d times and looked up %v", opened, r.fb.resolved)
		}
	})
	t.Run("redeploy --plan with no reader recorded", func(t *testing.T) {
		r := newRedeployRig(t, m3b11bNoReader)
		opened := 0
		r.configure = m3b11bCountOpens(&opened)
		b := decodedBound(t, r.plan(t))
		meta := r.meta(t)
		want := m3b11bUnreadNotice(meta, "none", readerRemedy(readerNone, meta))
		if !slices.Contains(noticesOf(b), want) || !strings.Contains(want, "'farcast reader init "+prodName+"'") {
			t.Errorf("the plan's notices are %q; want %q among them, naming reader init", noticesOf(b), want)
		}
		if opened != 0 || len(r.fb.resolved) != 0 {
			t.Errorf("an unread plan opened the provider %d times and looked up %v", opened, r.fb.resolved)
		}
	})
	t.Run("kernel deploy --plan with the reader not granted the registry", func(t *testing.T) {
		r := newKernelRig(t, func(m *config.InstanceMetadata) { m.Reader.Repository = "" })
		b := decodedBound(t, r.plan(t))
		meta, err := r.dir.LoadInstanceMetadata(writeName)
		if err != nil {
			stepFailed(t, "dir.LoadInstanceMetadata", err)
		}
		want := m3b11bUnreadNotice(meta, stateGrantedNotOn+registryPrefix(meta), grantRemedy(meta))
		if !slices.Contains(noticesOf(b), want) {
			t.Errorf("the plan's notices are %q; want %q among them", noticesOf(b), want)
		}
		if r.opened != 0 || len(r.fb.resolved) != 0 {
			t.Errorf("an unread plan opened the provider %d times and looked up %v", r.opened, r.fb.resolved)
		}
	})

	t.Run("build --plan with the reader not granted the registry", func(t *testing.T) {
		dir := config.Dir(t.TempDir())
		meteringInstance(t, dir, "p42")
		grantedReader(t, dir, "p42")
		m3b10cRecordEdit(t, dir, "p42", func(m *config.InstanceMetadata) { m.Reader.Repository = "" })
		opened := 0
		c := buildPlanCmd(t, &fakeJobs{accounts: fixtureAccounts()}, &fakeBuilder{}, &opened,
			"--repo", "https://github.com/example/repo.git", "--app", "api", "--builder-image", builderDigest, "--plan")
		providers := 0
		c.openProvider = func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
			providers++
			return &fakeProvider{}, nil
		}
		env, out, errb := testEnvBoth(dir, output.ModeJSON)
		if err := c.Run(t.Context(), env, []string{"p42"}); err != nil {
			t.Fatalf("build --plan = %s\n%s", m3b9dSaid(err), printable(errb.String()))
		}
		g := grantAfterImage(t, decodedBound(t, printedDocument(t, out.Bytes())))
		if g.State != plan.GrantUnknown || g.Shared != plan.GrantUnknown || g.Principal != uidMember(fixtureProjectNumber, "proj-1", fixtureBuilderUID) {
			t.Errorf("the push grant is %+v; want the recorded number's principals, both states unknown", g)
		}
		if providers != 0 || opened != 0 {
			t.Errorf("an unread push grant opened the provider %d times and the writer %d", providers, opened)
		}
	})
	t.Run("storage deploy --plan --grant-bucket with the reader not granted the bucket", func(t *testing.T) {
		r := newStorageRig(t, func(m *config.InstanceMetadata) { m.Reader.Bucket = "" })
		b := decodedBound(t, r.plan(t, "--grant-bucket"))
		g, _ := bucketGrantOf(b)
		if len(b.Blocked) != 0 || !g.Apply || g.State != plan.GrantUnknown || g.Shared != plan.GrantUnknown || g.Principal != rigMember {
			t.Errorf("the plan blocks %+v and binds %+v; want no block, the grant applied, both states unknown", b.Blocked, g)
		}
		if opened, _, _ := r.bg.counts(); opened != 0 {
			t.Errorf("an unread bucket grant opened the bucket IAM %d times", opened)
		}
		if r.opened == 0 {
			t.Error("the plan did not read the registry, which the reader was granted")
		}
	})

	operator := config.SystemImage{Origin: config.OriginOperator, Go: "go1.27.5", Farcast: testVersion, BuiltAt: testBuiltAt, Source: "/src/farcast"}
	development := config.SystemImage{Origin: config.OriginDevelopment, Go: "go1.27.5", Farcast: "dev", BuiltAt: testBuiltAt, Source: "/src/farcast"}
	gone := imageIn(components.FatLine.Name, "1")
	goneOnly := func(ref string) (string, error) {
		if ref == gone {
			return "", image.ErrNotFound
		}
		return notFoundForTags(ref)
	}
	for _, tc := range []struct {
		name    string
		edits   []rigEdit
		source  bool
		kind    string
		remedy  string
		actions []string
	}{
		{"a kept operator build gone", []rigEdit{recorded(func(m *config.InstanceMetadata) { recordFatLine(m, gone, operator) })}, false,
			"operator-built", "pass --source <dir> to rebuild it, or --embedded to deploy the image this farcast carries",
			[]string{"fatline " + plan.ImageKeepOperator, "shrike " + plan.ImagePush}},
		{"a kept development build gone", []rigEdit{recorded(func(m *config.InstanceMetadata) {
			recordFatLine(m, gone, development)
			shrike := development
			shrike.Image = imageIn(components.Shrike.Name, "2")
			recordSystemImage(m, components.Shrike.Name, shrike)
		})}, true, "development", "pass --source <dir> to rebuild it",
			[]string{"fatline " + plan.ImageKeepDevelopment, "shrike " + plan.ImageKeepDevelopment}},
	} {
		t.Run("--confirm, "+tc.name, func(t *testing.T) {
			r := newRedeployRig(t, append([]rigEdit{m3b11bReaderNotVerified}, tc.edits...)...)
			opened := 0
			count := m3b11bCountOpens(&opened)
			r.configure = func(d *fatlineDeployer) {
				if tc.source {
					asSourceBuild(d, "dev")
				}
				count(d)
			}
			r.fb.resolveFn = goneOnly
			doc := r.plan(t)
			if got := m3b11bImageActions(decodedBound(t, doc)); !slices.Equal(got, tc.actions) {
				t.Fatalf("the plan's images are %q; want %q", got, tc.actions)
			}
			if opened != 0 || len(r.fb.resolved) != 0 {
				t.Errorf("the unread plan opened the provider %d times and looked up %v", opened, r.fb.resolved)
			}
			_, stderr, err := r.run(t, output.ModeHuman, "--confirm", doc.Digest)
			want := fmt.Sprintf(msgKeptBuildGone, tc.kind, gone, prodName, tc.remedy+fmt.Sprintf(msgKeptBuildGoneElse, prodName))
			if err == nil || !strings.HasPrefix(err.Error(), want) || kindOf(classified(err)) != kindPlanChanged {
				t.Errorf("--confirm with the kept build gone = %s\nwant it to begin %q, plan_changed", m3b9dSaid(err), printable(want))
			}
			if tc.source && err != nil && strings.Contains(err.Error(), "--embedded") {
				t.Errorf("a source build's refusal names --embedded, which it would refuse")
			}
			if len(r.fp.ensured) != 1 || len(r.fb.embedded)+len(r.fb.built)+len(r.fc.applied) != 0 {
				t.Errorf("ensured %d, pushed %d, built %d and applied %d; want the ensure alone\n%s",
					len(r.fp.ensured), len(r.fb.embedded), len(r.fb.built), len(r.fc.applied), printable(stderr))
			}
			if !slices.Contains(r.fb.resolved, gone) {
				t.Errorf("the writer did not look the kept build up: %v", r.fb.resolved)
			}
		})
	}
	t.Run("--confirm, a foreign image under the version tag", func(t *testing.T) {
		r := newRedeployRig(t, m3b11bReaderNotVerified)
		r.fb.resolveFn = notFoundForTags
		doc := r.plan(t)
		if len(r.fb.resolved) != 0 {
			t.Errorf("the unread plan looked up %v", r.fb.resolved)
		}
		r.fb.resolveFn = foreignForTags
		_, stderr, err := r.run(t, output.ModeHuman, "--confirm", doc.Digest)
		if err != nil {
			t.Fatalf("--confirm of the unread plan's digest = %s\n%s", m3b9dSaid(err), printable(stderr))
		}
		for _, c := range []string{components.FatLine.Name, components.Shrike.Name} {
			if !strings.Contains(stderr, "points at "+sha("f")+", which is not the "+c+" image this farcast carries") {
				t.Errorf("--confirm did not warn of the foreign image under %s's version tag:\n%s", c, printable(stderr))
			}
		}
		if len(r.fb.embedded) != 2 {
			t.Errorf("pushed %d carried images; want both, over the tag", len(r.fb.embedded))
		}
	})
}
