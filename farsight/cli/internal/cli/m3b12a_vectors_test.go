package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
)

// The certificate-route vectors (ADR 0024 M3b.12): a fixed identity on the
// certificate route, on each vector's own record. vectorMeta and
// planVectorMeta keep the fallback identity, so no plan vector or digest
// moves. Every value is drawn-shaped and held by no other vector, so the
// leak lists find each by itself.
const (
	vecCertNumber    = "730518294607"
	vecCertPool      = "ujycjuom32htvjaurkjqdurunglynpbh"
	vecCertReaderPrv = "oi8tl2ummbkelm3lmpo5gn7tg69w00ax"
	vecCertWriterPrv = "shegtcvpo5slpfmummmkh04i326cm9qr"
	vecCertKnownPrv  = "wn1r6777275kcspw6noivvx412wgjjw9"
	vecCertReaderAcc = "avi42umwhgqo0npmarniq25y0ggx68"
	vecCertWriterAcc = "ar6zhn2mm7z0tlge61ht6z50f9y7o6"
	vecCertNodeAcc   = "tgy9wew0kbs6fxpq2i5hug2hkx7b4b"
	vecCertCondition = "q3fykcizuq9yzssj75a7qxp4i3b5t9"
	// vecPendingProject and the pending draws are the pending entries'
	// values, which no listing carries.
	vecPendingProject = "proj-beacon"
	vecPendingPool    = "aopnerxr7wtiuqo4b6ybg827qryilvrz"
	vecPendingAccount = "i15oa0syt5zv5hsb968pjpv82jtoot"
)

// vecCertSecrets are the certificate-route vectors' identity values and the
// accounts derived from them: what no document may carry.
func vecCertSecrets(t *testing.T) []string {
	t.Helper()
	out := []string{vecCertNumber, vecCertPool, vecCertReaderPrv, vecCertWriterPrv, vecCertKnownPrv,
		vecCertReaderAcc, vecCertWriterAcc, vecCertNodeAcc, vecCertCondition,
		vecPendingProject, vecPendingPool, vecPendingAccount}
	for _, acc := range []string{vecCertReaderAcc, vecCertWriterAcc, vecCertNodeAcc} {
		email, err := config.ServiceAccountEmail(acc, "proj-atlas")
		if err != nil {
			stepFailed(t, "config.ServiceAccountEmail", err)
		}
		out = append(out, email)
	}
	return out
}

// vectorCertIdentity is the vectors' certificate-route identity: the reader
// on the certificate route, its anchor ending at readerEnd, and the writer
// on writer, on the certificate route ending at writerEnd; one other
// device's provider is known.
func vectorCertIdentity(writer config.Route, readerEnd, writerEnd time.Time) *config.Identity {
	id := &config.Identity{
		ProjectNumber: vecCertNumber, Pool: vecCertPool,
		ReaderAccount: vecCertReaderAcc, WriterAccount: vecCertWriterAcc, NodeAccount: vecCertNodeAcc,
		ConditionTitle: vecCertCondition,
		Roles: []config.DeviceRole{
			{Role: config.RoleReader, Route: config.RouteCertificate, Provider: vecCertReaderPrv, AnchorNotAfter: readerEnd},
		},
		Known: []config.KnownProvider{{Provider: vecCertKnownPrv, Role: config.RoleReader}},
	}
	w := config.DeviceRole{Role: config.RoleWriter, Route: writer}
	if writer == config.RouteCertificate {
		w.Provider, w.AnchorNotAfter = vecCertWriterPrv, writerEnd
	}
	id.Roles = append(id.Roles, w)
	return id
}

// vectorCertMeta is vectorMeta with id as its identity, and its reader
// recorded under the reader account's email, granted, as on the certificate
// route.
func vectorCertMeta(t *testing.T, id *config.Identity) *config.InstanceMetadata {
	t.Helper()
	meta := vectorMeta()
	meta.Identity = id
	email, err := config.ServiceAccountEmail(id.ReaderAccount, meta.Project)
	if err != nil {
		stepFailed(t, "config.ServiceAccountEmail", err)
	}
	meta.Reader = &config.Reader{Email: email, GrantedAt: meta.Reader.GrantedAt, Scope: meta.Reader.Scope,
		Repository: meta.Reader.Repository, Bucket: meta.Reader.Bucket}
	if _, err := config.CheckedIdentity(meta); err != nil {
		stepFailed(t, "the vector's identity is refused", err)
	}
	return meta
}

// vecAnchorOK is an anchor's end far from the vectors' time.
var vecAnchorOK = vectorNow.Add(300 * 24 * time.Hour)

// certificateVectors are the world vectors of the certificate route and of
// install's own record (ADR 0024 M3b.12, V3 to V8).
func certificateVectors() []worldVector {
	both := func(t *testing.T, readerEnd, writerEnd time.Time) worldInputs {
		in := healthyInputs(t)
		in.Meta = vectorCertMeta(t, vectorCertIdentity(config.RouteCertificate, readerEnd, writerEnd))
		return in
	}
	return []worldVector{
		{"certificate_route", func(t *testing.T) worldInputs {
			// Both roles on the certificate route, their anchors far from
			// their end, and the pool's providers all known: this machine's
			// two and the one 'device known' recorded, less a deleted one
			// the count leaves out.
			in := both(t, vecAnchorOK, vecAnchorOK)
			in.Identity = identityInput{Read: true, Known: 2}
			return in
		}},
		{"anchor_expiring", func(t *testing.T) worldInputs {
			// The writer's anchor ends within 45 days: a warning, the
			// instance its subject, the writer its discriminator.
			in := both(t, vecAnchorOK, vectorNow.Add(30*24*time.Hour))
			in.Identity = identityInput{Read: true, Known: 2}
			return in
		}},
		{"unknown_provider", func(t *testing.T) worldInputs {
			// The pool trusts a provider this machine was never told of:
			// critical, until 'device add' makes a second device's
			// legitimate.
			in := both(t, vecAnchorOK, vecAnchorOK)
			in.Identity = identityInput{Read: true, Known: 2, Unknown: 1}
			return in
		}},
		{"fallback_route", func(t *testing.T) worldInputs {
			// The record 'install --google-made-key' writes (ADR 0024
			// M3b.14, §3.6): the writer on the Google-made key and no
			// reader, with the project's number, the three drawn accounts
			// and the condition's title, so the cluster is not read and the
			// identity section is skipped. Its writer raises fallback_route,
			// a warning (H3, the operator's F9).
			in := healthyInputs(t)
			in.Meta.Reader = nil
			in.Meta.Identity = fallback3Identity(in.Meta.Identity.ProjectNumber)
			p := &sectionProblem{Kind: kindCredentialMissing, Message: `instance "atlas" has no reader identity; run 'farcast reader init atlas'`}
			in.Apps = appsInput{Problem: p, Meter: meterInput{Problem: p}}
			in.Spend = spendInput{Problem: p}
			in.Policy = policyInput{Problem: p}
			return in
		}},
		{"identity_unreadable", func(t *testing.T) worldInputs {
			// IAM's API refused the reader's list (no pool viewer grant):
			// the section says so, and the providers are not read.
			in := both(t, vecAnchorOK, vecAnchorOK)
			in.Identity = identityInput{Problem: &sectionProblem{Kind: kindForbidden,
				Message: "kube: IAM refused the provider read (403 Forbidden, status PERMISSION_DENIED)"}}
			return in
		}},
		{"anchor_expired", func(t *testing.T) worldInputs {
			// The reader's anchor ended a day ago: the reader's open refuses
			// it before anything is sent, so the cluster sections and the
			// identity section carry credential_expired, and the tunnel's
			// still read.
			in := both(t, vectorNow.Add(-24*time.Hour), vecAnchorOK)
			p := &sectionProblem{Kind: kindCredentialExpired, Message: `instance "atlas"'s reader on the certificate route was not opened at ` +
				`the role's keys: the role's anchor on this machine has expired, and a human paste renews it; nothing was sent`}
			in.Apps = appsInput{Problem: p, Meter: meterInput{Problem: p}}
			in.Spend = spendInput{Problem: p}
			in.Policy = policyInput{Problem: p}
			in.Identity = identityInput{Problem: p}
			return in
		}},
	}
}

// pendingVectorEntry is one pending entry a vector writes.
type pendingVectorEntry struct {
	name  string
	kind  config.PendingKind
	state config.PendingState
	made  time.Time
}

// writePendingVector writes e as config.CreatePending writes it, with the
// pending values no listing may carry.
func writePendingVector(t *testing.T, dir config.Dir, e pendingVectorEntry) {
	t.Helper()
	p := &config.Pending{Kind: e.kind, Name: e.name, Provider: "gke", Project: vecPendingProject, Region: "europe-west4",
		CostLimit: config.CostLimit{Amount: 30, Currency: "USD", Period: "monthly"}, CreatedAt: e.made, State: e.state,
		Draw:  config.PendingDraw{Pool: vecPendingPool, ReaderAccount: vecPendingAccount},
		Route: config.RouteCertificate}
	if err := dir.CreatePending(e.name, p); err != nil {
		stepFailed(t, "dir.CreatePending", err)
	}
}

// instancesPendingVectorDir is V1's config directory: atlas, granted on the
// fallback routes, then five pending entries: a fresh install, a stale one,
// a device add, one whose pending.yaml does not parse and one with none.
func instancesPendingVectorDir(t *testing.T) config.Dir {
	t.Helper()
	dir := vectorConfigDir(t)
	meta := vectorMeta()
	writeRecord(t, dir, meta)
	if err := dir.SaveReaderKey(meta.Name, []byte("not read"), []byte("not read")); err != nil {
		t.Fatal(err)
	}
	if err := saveInstallerKeyFile(dir, meta.Name); err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	for _, e := range []pendingVectorEntry{
		{"beacon", config.PendingInstall, config.PendingKeysMade, vectorNow.Add(-day + 123456789)},
		{"comet", config.PendingInstall, config.PendingSetupShown, vectorNow.Add(-8 * day)},
		{"delta", config.PendingDeviceAdd, config.PendingCoordinatesReceived, vectorNow.Add(-2 * day)},
		{"ember", config.PendingInstall, config.PendingKeysMade, vectorNow.Add(-3 * day)},
	} {
		writePendingVector(t, dir, e)
	}
	if err := os.WriteFile(filepath.Join(dir.PendingDir(), "ember", "pending.yaml"), []byte("kind: [broken\nproject: "+vecPendingProject+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An install that stopped as it began: its entry, and nothing in it.
	if err := os.Mkdir(filepath.Join(dir.PendingDir(), "finch"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// saveInstallerKeyFile writes instance name's credentials.yaml, which
// instances tells by a stat and never reads.
func saveInstallerKeyFile(dir config.Dir, name string) error {
	return os.WriteFile(filepath.Join(dir.InstancePath(name), "credentials.yaml"), []byte("not read\n"), 0o600)
}

// instancesCertificateVectorDir is V2's config directory: atlas with both
// roles on the certificate route, this machine holding both roles' keys and
// the writer's anchor 30 days from its end; and beacon, this machine
// holding the reader alone, its anchor far from its end, and its kernel
// deployed with an apply that failed. The identity seam
// is devicekey's own, logged, for the rest of the test. roleIDs are the
// enrolled roles' IDs, which no listing may carry.
func instancesCertificateVectorDir(t *testing.T) (dir config.Dir, log *identityLog, roleIDs []string) {
	t.Helper()
	dir = vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	for _, v := range []struct {
		name      string
		writer    config.Route
		writerEnd time.Time
	}{
		{"atlas", config.RouteCertificate, vectorNow.Add(30 * 24 * time.Hour)},
		{"beacon", config.RouteNone, time.Time{}},
	} {
		meta := vectorMeta()
		meta.Name = v.name
		if v.name == "beacon" {
			meta.Kernel.Applied = false
		}
		if err := dir.CreateInstance(v.name); err != nil {
			t.Fatal(err)
		}
		f := setTestRoutes(t, dir, meta, testRoutes{Writer: v.writer, Reader: config.RouteCertificate, Fed: fake, Granted: true})
		roleIDs = append(roleIDs, f.Reader.ID().Hex())
		if f.Writer.LeafDER() != nil {
			roleIDs = append(roleIDs, f.Writer.ID().Hex())
		}
		for i := range meta.Identity.Roles {
			r := &meta.Identity.Roles[i]
			switch {
			case r.Route != config.RouteCertificate:
			case r.Role == config.RoleWriter:
				r.AnchorNotAfter = v.writerEnd
			default:
				r.AnchorNotAfter = vecAnchorOK
			}
		}
		if err := dir.SaveInstanceMetadata(v.name, meta); err != nil {
			t.Fatal(err)
		}
	}
	return dir, useCertificateSeams(t, fake), roleIDs
}

// instancesHandOffVectorDir is a config directory with three installs on the
// certificate route that stopped once their record was written: alder, whose
// cluster was asked for and whose release then stopped, beside an entry with
// no pending.yaml; birch, whose release found that none was asked for and
// stopped once its keys and its entry were gone; and cedar, as its hand-off
// left it. secrets are the values no listing may carry.
func instancesHandOffVectorDir(t *testing.T) (dir config.Dir, secrets []string) {
	t.Helper()
	dir = vectorConfigDir(t)
	useCertificateSeams(t, kubetest.NewFederation(t))
	for _, v := range []struct {
		name string
		left func(m *config.InstanceMetadata, entry, instance string) error
	}{
		{"alder", func(m *config.InstanceMetadata, entry, instance string) error {
			m.Status, m.ClusterAsked = config.InstanceDeleting, true
			return errors.Join(os.Rename(filepath.Join(entry, "identity"), filepath.Join(instance, "identity")),
				os.Remove(filepath.Join(entry, "pending.yaml")))
		}},
		{"birch", func(m *config.InstanceMetadata, entry, _ string) error {
			m.Status, m.CloudDeleted, m.ClusterNeverAsked = config.InstanceDeleting, true, true
			return os.RemoveAll(entry)
		}},
		{"cedar", func(*config.InstanceMetadata, string, string) error { return nil }},
	} {
		e := m3b14cPending(t, dir, v.name, "gke", config.RouteCertificate, config.PendingVerified, nil)
		e.p.CreatedAt = vectorNow.Add(-time.Hour)
		if err := dir.SavePending(v.name, e.p); err != nil {
			stepFailed(t, "dir.SavePending", err)
		}
		meta, err := handOffMeta(e.p, map[string]time.Time{config.RoleReader: vecAnchorOK, config.RoleWriter: vecAnchorOK}, vectorNow)
		if err != nil {
			stepFailed(t, "handOffMeta", err)
		}
		if err := dir.CreateInstance(v.name); err != nil {
			stepFailed(t, "dir.CreateInstance", err)
		}
		if err := v.left(meta, filepath.Join(dir.PendingDir(), v.name), dir.InstancePath(v.name)); err != nil {
			t.Fatal("the vector's directory could not be made")
		}
		if err := dir.SaveInstanceMetadata(v.name, meta); err != nil {
			stepFailed(t, "dir.SaveInstanceMetadata", err)
		}
		secrets = append(append(secrets, m3b14cValues(e)...), meta.Project, meta.Cluster)
	}
	return dir, secrets
}

// certificateStateCalls is what the identity seam logs for one instance on
// the certificate route in 'instances': the store's open for a state, then
// each certificate-route role's RoleState, the reader first.
func certificateStateCalls(writer bool) []identityCall {
	calls := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeState}, {Op: "RoleState", Role: kube.Reader, Purpose: purposeState}}
	if writer {
		calls = append(calls, identityCall{Op: "RoleState", Role: kube.Writer, Purpose: purposeState})
	}
	return calls
}
