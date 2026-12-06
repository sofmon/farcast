package cli

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ADR 0024 M3b.8 (fix round 3, U2): in a terminal, kernel deploy, storage
// deploy, build and run refuse a writer whose key this machine does not hold
// before anything else, on both of their interactive paths: with a granted
// reader (fallback 3, the writer the installer's key and the reader an
// uploaded key) and with no reader route (N1's summary). With credentials.yaml
// removed from this machine, each is refused credential_missing in the
// missing file's words (msgInstallerKeyMissing), by a stat
// (writerReadyHere), before the reader's gate and its reads, the summary and
// any question:
//   - nothing is asked, and its stdin is never read;
//   - no "Warning:" or "Continuing:" line is printed;
//   - nothing is sent: no request reaches the cluster fake, the reader's
//     token exchange included, and its reader seam is never asked for, nor
//     its writer, keyholder or provider;
//   - the installer's key is never opened as the writer, and neither
//     credentials.yaml nor the reader's key is read;
//   - no file changes.
//
// Until fix round 3 the granted path read the cluster as the reader first,
// and run's asked its billed fetch question, whose yes the writer then
// refused for the missing key.
func TestM3b8bAWriterKeyMissingHereIsRefusedBeforeTheReader(t *testing.T) {
	fakeDeployDefaults(t)
	want := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.google && r.summary }) {
		for _, route := range []m3b8dRoute{m3b8dFallback, m3b8dSummary} {
			t.Run(r.name+", "+string(route), func(t *testing.T) {
				row := planCommandNamed(t, r.name, r.shape)
				fx := m3b8dInstance(t, row, route)
				m3b8t1gNoInstallerKey(t, fx.dir, writeName)
				keys := m3b8dCountKeys(t)
				reads := observeConfigReads(t)
				before := treeFiles(t, string(fx.dir))
				run := m3b8dAsk(t, fx, keys, m3b8dCommand(t, row), row.args, "y\ny\ny\n", nil)
				if run.err == nil || run.err.Error() != want || kindOf(classified(run.err)) != kindCredentialMissing {
					t.Errorf("%s in a terminal with no installer key here = %s; want %q, credential_missing", r.name, m3b8dSaid(fx.dir, run.err), want)
				}
				if run.read || run.end.asked {
					t.Errorf("%s read its stdin (%t) or asked (%t) before refusing", r.name, run.read, run.end.asked)
				}
				for _, line := range []string{"Warning:", "Continuing:"} {
					if strings.Contains(run.errb, line) {
						t.Errorf("%s printed a %q line before refusing", r.name, line)
					}
				}
				m3b8t2fNothingOpened(t, r.name, fx, row)
				if len(keys.Kinds()) != 0 || readsCredentials(fx.dir, writeName, reads()) {
					t.Errorf("%s opened the installer's key as the writer %d times, or read credentials.yaml", r.name, len(keys.Kinds()))
				}
				if slices.ContainsFunc(reads(), func(p string) bool { return filepath.Base(p) == "reader.key" }) {
					t.Errorf("%s opened its reader, reading reader.key", r.name)
				}
				sameFiles(t, r.name, before, treeFiles(t, string(fx.dir)))
			})
		}
	}
}

// ADR 0024 M3b.8 (fix round 3, U1): the installer key's refusals say
// nothing of what was sent, since a plan's reader may have read the cluster
// before them. build's, kernel deploy's and storage deploy's --plan on
// fallback 3, with no credentials.yaml on this machine, read the cluster as
// the reader (its token exchange and its GETs) and only then load the
// installer's key for their Google reads, which refuses credential_missing
// in the missing file's words alone, with no "nothing was sent"; nothing is
// written, and the writer is never opened.
func TestM3b8bAPlansKeyRefusalFollowsItsReadersReads(t *testing.T) {
	fakeDeployDefaults(t)
	want := fmt.Sprintf(msgInstallerKeyMissing, writeName, writeName)
	for _, r := range m3b8dRowsWhere(func(r m3b8dRow) bool { return r.google && r.summary && r.name != "run" }) {
		t.Run(r.name+" --plan", func(t *testing.T) {
			row := planCommandNamed(t, r.name, r.shape)
			fx := m3b8dInstance(t, row, m3b8dFallback)
			m3b8t1gNoInstallerKey(t, fx.dir, writeName)
			keys := m3b8dCountKeys(t)
			run := m3b8dScript(t, fx, keys, m3b8dCommand(t, row, "--plan"), row.args)
			if run.end.reads == 0 {
				t.Fatalf("guard: %s --plan made no read as the reader before it returned %s; the row proves nothing of what was sent", r.name, m3b8dSaid(fx.dir, run.err))
			}
			if run.err == nil || run.err.Error() != want || strings.Contains(run.err.Error(), "nothing was sent") ||
				kindOf(classified(run.err)) != kindCredentialMissing {
				t.Errorf("%s --plan with no installer key here, after %d reads as the reader = %s; want %q, without \"nothing was sent\", credential_missing",
					r.name, run.end.reads, m3b8dSaid(fx.dir, run.err), want)
			}
			if len(keys.Kinds()) != 0 || run.end.writes != 0 {
				t.Errorf("%s --plan opened the writer %d times, and sent %d requests that were not the reader's reads", r.name, len(keys.Kinds()), run.end.writes)
			}
		})
	}
}
