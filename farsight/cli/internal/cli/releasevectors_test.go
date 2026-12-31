package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck"
)

// release's vectors (the install wizard's W7): its plans under testdata/plan,
// and its result and its new kind's envelope under testdata/install, whose
// documents begin as its result does and which the FarSight app has a copy
// of. Each is made by running the command on the vectors' record.

// releaseVectorCommand is release at the vectors' clock, over a fake
// provider.
func releaseVectorCommand(t *testing.T, flags ...string) Command {
	return withFlags(t, &releaseCommand{now: vectorClock, openProvider: func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
		return &fakeProvider{}, nil
	}}, flags...)
}

// releaseVectorIdentity puts meta on the certificate route, in a project its
// setup made.
func releaseVectorIdentity(meta *config.InstanceMetadata) {
	meta.Identity = vectorCertIdentity(config.RouteCertificate, vecAnchorOK, vecAnchorOK)
	meta.ProjectOrigin = config.ProjectFromSetup
	meta.Registry.Repository, meta.Registry.Location = "farcast-atlas", meta.Region
	meta.Reader.Email, meta.Reader.KeyID = vecCertReaderAcc+"@proj-atlas.iam.gserviceaccount.com", ""
}

// releaseVectorKeys enrols this machine's two roles for atlas, as an install
// left them.
func releaseVectorKeys(t *testing.T, dir config.Dir) {
	t.Helper()
	useCertificateSeams(t, kubetest.NewFederation(t))
	idDir, err := dir.InstanceIdentityDir("atlas")
	if err != nil {
		stepFailed(t, "dir.InstanceIdentityDir", err)
	}
	if _, _, err := devicekey.Enrol(vectorDraws(7), idDir, []devicekey.Role{devicekey.Reader, devicekey.Writer}, vectorNow); err != nil {
		stepFailed(t, "devicekey.Enrol", err)
	}
}

// releaseVectorBucket makes the recorded bucket a fake one, which it returns,
// holding objects of the sizes given, whose count fails with listErr.
func releaseVectorBucket(t *testing.T, dir config.Dir, listErr error, sizes ...int) *fakeStorage {
	t.Helper()
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	bucket := meta.Storage.Bucket
	f := giveStorage(t, dir, "atlas", sizes...)
	f.listErr = listErr
	if _, err := dir.UpdateInstanceMetadata("atlas", func(m *config.InstanceMetadata) error {
		m.Storage.Bucket = bucket
		return nil
	}); err != nil {
		stepFailed(t, "dir.UpdateInstanceMetadata", err)
	}
	return f
}

// releasePlanVectors are planVectors' release rows.
func releasePlanVectors() []planVector {
	return []planVector{
		// The certificate route, an empty bucket, and a keeper on a phone.
		{"release", releaseVectorIdentity, releaseVectorCommand, []string{"atlas"}, nil, func(t *testing.T, dir config.Dir) {
			releaseVectorKeys(t, dir)
			releaseVectorBucket(t, dir, nil)
		}, false},
		// The same instance with data, and --delete-data.
		{"release_delete_data", releaseVectorIdentity, releaseVectorCommand, []string{"atlas"}, []string{"--delete-data"}, func(t *testing.T, dir config.Dir) {
			releaseVectorKeys(t, dir)
			releaseVectorBucket(t, dir, nil, 10, 20)
			vectorKeyring(t, dir)
		}, false},
		// A reader whose count failed.
		{"release_not_counted", releaseVectorIdentity, releaseVectorCommand, []string{"atlas"}, nil, func(t *testing.T, dir config.Dir) {
			releaseVectorKeys(t, dir)
			releaseVectorBucket(t, dir, errors.New("the reader's read failed"))
		}, false},
		// The Google-made key and an uploaded reader, whose record names
		// nothing of a setup, and no bucket, with a keyring.
		{"release_no_bucket", func(m *config.InstanceMetadata) { m.Storage, m.Reader.Bucket = nil, "" }, releaseVectorCommand, []string{"atlas"}, nil,
			func(t *testing.T, dir config.Dir) {
				vectorKey(t, dir)
				vectorReaderKey(t, dir)
				vectorKeyring(t, dir)
			}, false},
		// An earlier release's finish.
		{"release_finish", func(m *config.InstanceMetadata) {
			releaseVectorIdentity(m)
			m.Status, m.CloudDeleted = config.InstanceDeleting, true
		}, releaseVectorCommand, []string{"atlas"}, nil, releaseVectorKeys, false},
		// An install that stopped in its hand-off, before it asked for a
		// cluster.
		{"release_handoff_stopped", releaseVectorHandOff, releaseVectorCommand, []string{"atlas"}, nil, func(t *testing.T, dir config.Dir) {
			useCertificateSeams(t, kubetest.NewFederation(t))
			p := vectorPending(config.PendingVerified)
			p.PlanKey = testPlanKey(t)
			// No entry is made beside a record, so the record steps aside.
			record, aside := dir.InstancePath("atlas"), filepath.Join(t.TempDir(), "atlas")
			if err := os.Rename(record, aside); err != nil {
				stepFailed(t, "os.Rename", err)
			}
			makeVectorPending(t, dir, p, true)
			if err := os.Rename(aside, record); err != nil {
				stepFailed(t, "os.Rename", err)
			}
		}, false},
	}
}

// releaseVectorHandOff makes meta the record that the vectors' pending install
// hands off to.
func releaseVectorHandOff(meta *config.InstanceMetadata) {
	made, err := handOffMeta(vectorPending(config.PendingVerified),
		map[string]time.Time{config.RoleReader: vecAnchorOK, config.RoleWriter: vecAnchorOK}, vectorNow)
	if err != nil {
		panic("the vectors' pending install makes no record")
	}
	*meta = *made
}

// TestReleaseBlockedPlanVector is the plan of a bucket that holds data
// without --delete-data: blocked, with no fact, and with no count of what the
// bucket holds.
func TestReleaseBlockedPlanVector(t *testing.T) {
	usePlanVectorStamp(t)
	v := releasePlanVectors()[1]
	v.flags = nil
	_, out, err := runPlanVector(t, v, "--plan")
	if err != nil {
		t.Fatal(printable(err.Error()))
	}
	b := decodedBound(t, printedDocument(t, out.Bytes()))
	if len(b.Facts) != 0 || len(b.Blocked) != 1 || b.Blocked[0] != (plan.Block{Kind: kindBucketHoldsData, Message: b.Blocked[0].Message}) {
		t.Fatalf("the plan holds %d facts and the blocks %+v", len(b.Facts), b.Blocked)
	}
	quotesNoneOf(t, "the blocked plan", out.String(), append(vecCertSecrets(t), "2 object", "30 B"))
	checkVector(t, "plan", "release_blocked", out.Bytes())
}

// TestReleasePlanVectorsNameNoSecretID: no plan names the project's number, a
// drawn ID or an account, on any route.
func TestReleasePlanVectorsNameNoSecretID(t *testing.T) {
	usePlanVectorStamp(t)
	for _, v := range releasePlanVectors() {
		_, out, err := runPlanVector(t, v, "--plan")
		if err != nil {
			t.Fatalf("%s: %s", v.name, printable(err.Error()))
		}
		quotesNoneOf(t, v.name, out.String(), append(vecCertSecrets(t), readerEmail("atlas", "proj-atlas"), vectorIdentity().ProjectNumber, "gserviceaccount", "PROJECT="))
	}
}

// releaseVectorRun is release with flags on v's record, in JSON, confirmed by
// its plan's digest.
func releaseVectorRun(t *testing.T, v planVector) (dir config.Dir, out *bytes.Buffer, err error) {
	t.Helper()
	dir = vectorConfigDir(t)
	meta := planVectorMeta()
	v.edit(meta)
	writeRecord(t, dir, meta)
	v.prepare(t, dir)
	run := func(answer ...string) (*bytes.Buffer, error) {
		env, out := testEnv(dir, output.ModeJSON)
		err := v.cmd(t, append(append([]string(nil), v.flags...), answer...)...).Run(t.Context(), env, v.args)
		if err != nil {
			env.Printer.PrintError(classified(err), exitCodeOf(err))
		}
		return out, err
	}
	doc, err := run("--plan")
	if err != nil {
		t.Fatal(printable(err.Error()))
	}
	out, err = run("--confirm", printedDocument(t, doc.Bytes()).Digest)
	return dir, out, err
}

// TestReleaseResultVectors: the result of a release on the certificate route,
// its teardown block with it; of one with the Google-made key and an uploaded
// reader, which prints no block; of a finish; and of an install that stopped
// in its hand-off, where there was no cluster to delete.
func TestReleaseResultVectors(t *testing.T) {
	useVectorInstallStamp(t)
	rows := releasePlanVectors()
	for _, tc := range []struct {
		name string
		v    planVector
	}{{"release_result", rows[1]}, {"release_result_no_teardown", rows[3]}, {"release_result_finish", rows[4]}, {"release_result_handoff", rows[5]}} {
		t.Run(tc.name, func(t *testing.T) {
			dir, out, err := releaseVectorRun(t, tc.v)
			if err != nil {
				t.Fatal(printable(err.Error()))
			}
			quotesNoneOf(t, "the result", out.String(), []string{vecCertNumber, vecCertCondition, dir.Path()})
			checkVector(t, "install", tc.name, out.Bytes())
		})
	}
}

// TestReleaseErrorVector is the envelope of a release that the writer's count
// stopped: the plan could not say what the bucket holds, and it holds data.
func TestReleaseErrorVector(t *testing.T) {
	v := releasePlanVectors()[0]
	v.edit = func(m *config.InstanceMetadata) {
		releaseVectorIdentity(m)
		m.Reader.Bucket = "" // no reader may read it
	}
	v.prepare = func(t *testing.T, dir config.Dir) {
		releaseVectorKeys(t, dir)
		releaseVectorBucket(t, dir, nil, 10, 20)
	}
	dir, out, err := releaseVectorRun(t, v)
	if kindOf(classified(err)) != kindBucketHoldsData {
		t.Fatalf("release = %v; want bucket_holds_data", err)
	}
	quotesNoneOf(t, "the envelope", out.String(), append(vecCertSecrets(t), dir.Path()))
	checkVector(t, "install", "error_bucket_holds_data", out.Bytes())
}
