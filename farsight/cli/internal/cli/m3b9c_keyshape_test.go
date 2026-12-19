package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.9, decision 10 (the design's §14 departure 5, confirmed and
// recorded, not changed): kube.TokenSourceFor's key route, which every
// planck call takes since M3b.9, admits only an email of
// GenerateAccessTokenPath's shape, while install and the cluster's own key
// route admit any service account's email under .iam.gserviceaccount.com.
// An installer key whose email is of another shape is therefore accepted by
// install and writes the cluster, and is refused for every registry call,
// so such an instance's first connect is refused at its registry step,
// after install has created, and billed, its cluster [inf: the cost]. It
// was recorded as a dead end, which install's --credentials closed at ADR
// 0024 M3b.10 (O1 (c)) by refusing such a key before it created anything
// (kube.CheckServiceAccountKey); since M3b.14 fallback 3 refuses one as
// --google-made-key (readGoogleMadeKey;
// TestGoogleMadeKeyMustNameTheDrawnWriter), so only a credentials.yaml
// written another way holds one.

// m3b9cOtherShapeEmail is a service account's email under
// .iam.gserviceaccount.com whose project part is not a project ID's shape:
// a dotted one, as a domain-scoped project's account's would be [inf].
const m3b9cOtherShapeEmail = "farcast-installer@atlas-proj.example.com.iam.gserviceaccount.com"

// m3b9cOtherShapeKey is installKeyJSON's key, its email m3b9cOtherShapeEmail.
func m3b9cOtherShapeKey(t *testing.T) []byte {
	t.Helper()
	b, err := installKeyJSON()
	if err != nil {
		t.Fatal("the test key could not be made")
	}
	var key map[string]string
	if err := json.Unmarshal(b, &key); err != nil {
		t.Fatal("the test key does not decode")
	}
	key["client_email"] = m3b9cOtherShapeEmail
	out, err := json.Marshal(key)
	if err != nil {
		t.Fatal("the test key does not encode")
	}
	return out
}

// m3b9cTokenSourceRefusal is kube.TokenSourceFor's refusal of a key whose
// email is not a Google service account's of GenerateAccessTokenPath's
// shape: the part, never its value. A role source's resolution drops kube's
// "; nothing was sent" from it (ADR 0024 M3b.9 fix round 1, T-1): it is
// reached at a command's registry step, after the command may have sent
// requests (under --yes, the writer's cluster read), so it says nothing of
// what was sent.
const m3b9cTokenSourceRefusal = "kube: the token source has no usable service account"

// m3b9cRefusedForTheRegistry fails t unless err is TokenSourceFor's refusal
// of the email's shape, as a role source's resolution gives it, word for
// word, kube.ErrCredentialInvalid, kind credential_missing, quoting nothing
// of the email.
func m3b9cRefusedForTheRegistry(t *testing.T, what string, err error) {
	t.Helper()
	switch {
	case err == nil:
		t.Errorf("%s was not refused", what)
	case err.Error() != m3b9cTokenSourceRefusal || !errors.Is(err, kube.ErrCredentialInvalid):
		t.Errorf("%s was refused in other words\n got %q\nwant %q", what, printable(err.Error()), m3b9cTokenSourceRefusal)
	case kindOf(classified(err)) != kindCredentialMissing:
		t.Errorf("%s was refused with kind %s; want %s", what, kindOf(classified(err)), kindCredentialMissing)
	}
	if err != nil && strings.Contains(err.Error(), "example.com") {
		t.Errorf("%s's refusal quotes the key's email", what)
	}
}

// Decision 10's dead end, step by step: install's own check of
// --google-made-key (ADR 0024 M3b.14; --credentials' since M3b.10) refuses
// a key whose email is of another shape, a usage error; on
// a record whose credentials.yaml holds one all the same, the instance's
// writer, on the Google-made-key route, opens with it after consent and a
// cluster client is built for the instance's Google endpoint (nothing is
// sent); and the writer's role source planck is opened with refuses it when
// the real opener resolves it, in TokenSourceFor's words less its "; nothing
// was sent", credential_missing. Since ADR 0024 M3b.11 a plan's reads are
// the reader's before consent and never meet the key; under --yes they are
// the writer's. So connect's first deploy under --yes (whose writer opens at
// once, for the plan's cluster reads) is refused at its registry step in
// those words: planck is never opened, nothing is applied, pushed or
// ensured, and the instance's directory is as it was.
func TestM3b9cAnInstallerKeyOfAnotherShapeWritesTheClusterAndNotTheRegistry(t *testing.T) {
	key := m3b9cOtherShapeKey(t)

	path := filepath.Join(t.TempDir(), "key.json")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal("the key file could not be written")
	}
	pending := &config.Pending{Kind: config.PendingInstall, Name: "atlas", Project: "atlas-proj", Route: config.RouteGoogleMadeKey}
	if _, _, err := readGoogleMadeKey(path, pending); err == nil || exitCodeOf(err) != 2 ||
		err.Error() != "--google-made-key does not hold a key the instance's writer could open, so nothing was sent: "+
			"kube: the token source has no usable service account; nothing was sent; it must be a JSON key of the writer account "+
			"the block's last steps name, with its RSA private key, Google's token endpoint and Google's universe" {
		t.Errorf("install's check of the key: %s (exit %d); want its usage refusal of the email's shape", m3b9dSaid(err), exitCodeOf(err))
	}

	dir, meta := m3b9aRecord(t, config.RouteGoogleMadeKey)
	if err := dir.SaveInstanceCredentials("atlas", &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(key)}); err != nil {
		t.Fatal("credentials.yaml could not be saved")
	}
	cl, err := openCluster(clusterRef{Dir: dir, Meta: meta, Identity: kube.Writer, Warn: &bytes.Buffer{}, Consent: writerConsent(consentYes, true)})
	if err != nil || cl == nil {
		t.Fatalf("the cluster's writer refused the key (kind %s)", kindOf(classified(err)))
	}

	writer, err := writerSource(dir, meta, writerConsent(consentYes, true))
	if err != nil {
		t.Fatalf("writerSource: %s", printable(err.Error()))
	}
	_, err = defaultProviderOpener(meta, writer)
	m3b9cRefusedForTheRegistry(t, "the writer's source", err)

	for _, row := range []struct {
		name  string
		flags []string
	}{{"--yes", []string{"--yes"}}} {
		t.Run("connect "+row.name, func(t *testing.T) {
			r := newConnectRig(t)
			if err := r.dir.SaveInstanceCredentials(prodName, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: string(key)}); err != nil {
				t.Fatal("credentials.yaml could not be saved")
			}
			fp := &fakeProvider{}
			pk := newM3b9cPlanck(t, fp, false)
			opens := &m3b9aOpens{}
			r.configure = func(d *fatlineDeployer) { d.openProvider = pk.open(opens) }
			before := treeOf(t, r.dir.Path())
			out, errb, err := r.run(t, output.ModeJSON, row.flags...)
			m3b9cRefusedForTheRegistry(t, "connect "+row.name, err)
			if got := opens.got(); !slices.Equal(got, []m3b9aOpen{{sourceWriter, devicekey.ConsentYes}}) {
				t.Errorf("connect %s opened %v; want the writer's source alone, at its plan's registry step", row.name, got)
			}
			if pk.opened() != 0 || len(fp.ensured) != 0 || len(r.fc.applied) != 0 || len(r.fb.embedded)+len(r.fb.built)+len(r.fb.resolved) != 0 || out != "" || errb != "" {
				t.Errorf("connect %s: planck opened %d providers, %d ensures, %d applies, %d images resolved, pushed or built; printed %d and %d bytes",
					row.name, pk.opened(), len(fp.ensured), len(r.fc.applied), len(r.fb.embedded)+len(r.fb.built)+len(r.fb.resolved), len(out), len(errb))
			}
			sameTree(t, "connect "+row.name, before, treeOf(t, r.dir.Path()))
		})
	}
}
