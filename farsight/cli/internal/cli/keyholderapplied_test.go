package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// The keyholder is recorded as deployed before its workload is applied, so
// that a failed apply can be torn down, and as applied only after the apply
// went through, as the kernel is. A redeploy starts at not applied again.
func TestStorageDeployRecordsTheKeyholderAppliedOnlyOnceItIs(t *testing.T) {
	recorded := func(t *testing.T, r *storageRig) *config.Keyholder {
		t.Helper()
		meta, err := r.dir.LoadInstanceMetadata(writeName)
		if err != nil {
			t.Fatal(err)
		}
		if meta.Keyholder == nil {
			t.Fatal("the deploy recorded no keyholder")
		}
		return meta.Keyholder
	}
	// atWorkload runs do once the workload's stream has landed: the second
	// stream of a deploy, after the keyholder's account.
	atWorkload := func(r *storageRig, do func()) {
		r.fc.onApply = func() {
			if len(r.fc.applied) == 2 {
				do()
			}
		}
	}
	redeployed := &config.Keyholder{Deployed: true, Applied: true, Replicas: 2, Scope: "app", Generation: 7}
	for _, row := range []struct {
		name string
		had  *config.Keyholder
	}{{"a first deploy", nil}, {"a redeploy of an applied one", redeployed}} {
		edit := func(m *config.InstanceMetadata) {
			m.Keyholder = nil
			if row.had != nil {
				had := *row.had
				m.Keyholder = &had
			}
		}
		// carried fails t unless a redeploy kept what the record held of the
		// keyholder's keys.
		carried := func(t *testing.T, got *config.Keyholder) {
			t.Helper()
			if row.had != nil && (got.Scope != row.had.Scope || got.Generation != row.had.Generation) {
				t.Errorf("recorded %+v; want the scope and generation of %+v", got, row.had)
			}
		}

		t.Run(row.name+", applied", func(t *testing.T) {
			r := newStorageRig(t, edit)
			atWorkload(r, func() {
				if got := recorded(t, r); !got.Deployed || got.Applied {
					t.Errorf("while the workload is applied the record holds %+v; want it deployed and not applied", got)
				}
			})
			if _, stderr, err := r.run(t, "--yes"); err != nil {
				t.Fatalf("storage deploy --yes: %v\n%s", err, stderr)
			}
			got := recorded(t, r)
			if !got.Deployed || !got.Applied {
				t.Errorf("recorded %+v; want it deployed and applied", got)
			}
			carried(t, got)
		})
		t.Run(row.name+", its workload refused", func(t *testing.T) {
			r := newStorageRig(t, edit)
			atWorkload(r, func() { r.fc.applyErr = errors.New("the API server refused it") })
			stdout, _, err := r.run(t, "--yes")
			if err == nil || !strings.Contains(err.Error(), "deploy the keyholder: the API server refused it") || stdout != "" {
				t.Fatalf("storage deploy --yes = %v, printing %q; want the apply's refusal and no result", err, stdout)
			}
			got := recorded(t, r)
			if !got.Deployed || got.Applied {
				t.Errorf("recorded %+v; want it deployed and not applied", got)
			}
			carried(t, got)
		})
		t.Run(row.name+", its keys handed over meanwhile", func(t *testing.T) {
			r := newStorageRig(t, edit)
			atWorkload(r, func() {
				m3b10cRecordEdit(t, r.dir, writeName, func(m *config.InstanceMetadata) { m.Keyholder.Generation = 9 })
			})
			if _, stderr, err := r.run(t, "--yes"); err != nil {
				t.Fatalf("storage deploy --yes: %v\n%s", err, stderr)
			}
			if got := recorded(t, r); !got.Applied || got.Generation != 9 {
				t.Errorf("recorded %+v; want it applied, with the generation handed over", got)
			}
		})
		t.Run(row.name+", deployed by another command meanwhile", func(t *testing.T) {
			r := newStorageRig(t, edit)
			atWorkload(r, func() {
				m3b10cRecordEdit(t, r.dir, writeName, func(m *config.InstanceMetadata) { m.Keyholder.Replicas = 3 })
			})
			stdout, _, err := r.run(t, "--yes")
			if err == nil || !errors.Is(err, config.ErrMetadataConflict) || stdout != "" {
				t.Fatalf("storage deploy --yes = %v, printing %q; want the record's conflict and no result", err, stdout)
			}
			for _, want := range []string{
				"the keyholder was applied but recording it failed: ",
				"the keyholder was recorded as deployed, the keyholder's workload was applied, and nothing else was written",
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the refusal does not say %q: %v", want, err)
				}
			}
			if got := recorded(t, r); got.Applied || got.Replicas != 3 {
				t.Errorf("recorded %+v; want the other deploy's record as it was", got)
			}
		})
		t.Run(row.name+", another part's record written meanwhile", func(t *testing.T) {
			r := newStorageRig(t, edit)
			atWorkload(r, func() {
				m3b10cRecordEdit(t, r.dir, writeName, func(m *config.InstanceMetadata) { m.Carrier.Endpoint = "192.0.2.77:8443" })
			})
			if _, stderr, err := r.run(t, "--yes"); err != nil {
				t.Fatalf("storage deploy --yes: %v\n%s", err, stderr)
			}
			if got := recorded(t, r); !got.Applied {
				t.Errorf("recorded %+v; want it applied", got)
			}
			meta, err := r.dir.LoadInstanceMetadata(writeName)
			if err != nil || meta.Carrier.Endpoint != "192.0.2.77:8443" {
				t.Errorf("the other command's carrier is %+v (%v); want it kept", meta.Carrier, err)
			}
		})
	}
}
