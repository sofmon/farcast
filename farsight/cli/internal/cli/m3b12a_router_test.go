package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// ADR 0024 M3b.12, S2b and R18b: the router warns, on stderr before a
// command runs, of a pending install or device add left 7 days or more and
// of a certificate-route anchor within 45 days of its end or past it.

// setRouterNow sets the router's clock for the rest of the test.
func setRouterNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := routerNow
	routerNow = func() time.Time { return now }
	t.Cleanup(func() { routerNow = prev })
}

// routerRun runs args through the router on dir's config and returns
// stdout, stderr and the exit code.
func routerRun(t *testing.T, dir config.Dir, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"farcast", "--config", dir.Path()}, args...), strings.NewReader(""), &out, &errb)
	return out.String(), errb.String(), code
}

// routerRunBounded is routerRun that fails t if the router does not answer
// within 10 seconds, releasing each of fifos so the test can end.
func routerRunBounded(t *testing.T, dir config.Dir, fifos []string, args ...string) (string, string) {
	t.Helper()
	type result struct{ out, errOut string }
	done := make(chan result, 1)
	go func() {
		out, errOut, _ := routerRun(t, dir, args...)
		done <- result{out, errOut}
	}()
	select {
	case r := <-done:
		return r.out, r.errOut
	case <-time.After(10 * time.Second):
		for _, p := range fifos {
			if w, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = w.Close()
			}
		}
		<-done
		t.Fatal("the router blocked on a FIFO")
	}
	return "", ""
}

// warningLines are the lines of stderr that begin "warning: ".
func warningLines(stderr string) []string {
	var out []string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, "warning: ") {
			out = append(out, l)
		}
	}
	return out
}

// TestRouterWarnsOfAStalePendingInstall is R18b: no warning at 6 days 23
// hours and one at 7 days, for an install and for a device add, each with
// its own remedy; none for an entry that cannot be read, nor for a pending
// directory whose name 'farcast install' refuses, which ListPending passes
// over; and stdout the same bytes with the warning and without it, in both
// output modes.
func TestRouterWarnsOfAStalePendingInstall(t *testing.T) {
	made := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	install := "warning: pending install \"comet\" has waited since 2026-11-01 (7 days); 'farcast install --name comet --coordinates <line>' " +
		"resumes it and 'farcast install --name comet --abandon' removes it, from M3b.14"
	deviceAdd := "warning: pending device add \"delta\" has waited since 2026-11-01 (7 days); 'farcast device add delta' resumes it " +
		"and 'farcast device add delta --abandon' removes it, from M3b.16"
	for _, row := range []struct {
		name string
		kind config.PendingKind
		want string
	}{
		{"comet", config.PendingInstall, install},
		{"delta", config.PendingDeviceAdd, deviceAdd},
	} {
		t.Run(string(row.kind), func(t *testing.T) {
			dir := vectorConfigDir(t)
			writePendingVector(t, dir, pendingVectorEntry{row.name, row.kind, config.PendingSetupShown, made})
			for _, mode := range []string{"human", "json"} {
				setRouterNow(t, made.Add(7*24*time.Hour-time.Hour))
				quiet, quietErr, code := routerRun(t, dir, "-o", mode, "version")
				if code != 0 || len(warningLines(quietErr)) != 0 {
					t.Errorf("-o %s at 6 days 23 hours: exit %d, warned %q", mode, code, warningLines(quietErr))
				}
				setRouterNow(t, made.Add(7*24*time.Hour))
				loud, loudErr, code := routerRun(t, dir, "-o", mode, "version")
				if got := warningLines(loudErr); code != 0 || len(got) != 1 || got[0] != row.want {
					t.Errorf("-o %s at 7 days: exit %d, warned %q; want %q", mode, code, got, row.want)
				}
				if loud != quiet {
					t.Errorf("-o %s: stdout moved with the warning:\n%q\n%q", mode, quiet, loud)
				}
			}
		})
	}
	t.Run("none for an entry that cannot be read", func(t *testing.T) {
		dir := vectorConfigDir(t)
		writePendingVector(t, dir, pendingVectorEntry{"comet", config.PendingInstall, config.PendingSetupShown, made})
		if err := os.WriteFile(filepath.Join(dir.PendingDir(), "comet", "pending.yaml"), []byte("kind: [broken\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		writePendingVector(t, dir, pendingVectorEntry{"golf", config.PendingInstall, config.PendingSetupShown, made})
		fifos := fifoInPlaceOf(t, filepath.Join(dir.PendingDir(), "golf", "pending.yaml"))
		setRouterNow(t, made.Add(30*24*time.Hour))
		_, errOut := routerRunBounded(t, dir, fifos, "version")
		if got := warningLines(errOut); len(got) != 0 {
			t.Errorf("warned %q of entries that cannot be read", got)
		}
	})
	t.Run("none for a name install refuses", func(t *testing.T) {
		dir := vectorConfigDir(t)
		writePendingVector(t, dir, pendingVectorEntry{"comet", config.PendingInstall, config.PendingSetupShown, made})
		if err := os.Rename(filepath.Join(dir.PendingDir(), "comet"), filepath.Join(dir.PendingDir(), "Comet_Old")); err != nil {
			t.Fatal(err)
		}
		setRouterNow(t, made.Add(30*24*time.Hour))
		_, errOut, _ := routerRun(t, dir, "version")
		if got := warningLines(errOut); len(got) != 0 {
			t.Errorf("warned %q of a directory ListPending passes over", got)
		}
	})
}

// anchorRecord writes a record named name, any name, holding identity id,
// as ListInstances would find it, with no identity store: the router reads
// the record alone.
func anchorRecord(t *testing.T, dir config.Dir, name string, id *config.Identity) {
	t.Helper()
	meta := vectorMeta()
	meta.Name, meta.Identity = name, id
	if err := dir.CreateInstance(name); err != nil {
		t.Fatal(err)
	}
	if err := dir.SaveInstanceMetadata(name, meta); err != nil {
		t.Fatal(err)
	}
}

// TestRouterWarnsOfAnAnchor: a line for each certificate-route role whose
// anchor ends within 45 days, from 45 days before its end and not a second
// earlier, and "ended" a second after the end and not at it; a record
// directory whose name 'farcast install' would refuse is quoted, in the
// line and in the remedy; and no line, within the bound, for a record that
// cannot be read, whose identity is refused, or whose metadata.yaml is a
// FIFO. The router opens no identity store, and the config package reads
// nothing under identity/.
func TestRouterWarnsOfAnAnchor(t *testing.T) {
	end := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	opened := 0
	prev := identityOpener
	identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
		opened++
		return nil, errors.New("the router opened an identity store")
	}
	t.Cleanup(func() { identityOpener = prev })

	dir := vectorConfigDir(t)
	anchorRecord(t, dir, "atlas", vectorCertIdentity(config.RouteCertificate, end, end))
	ends := func(name string, days int) string {
		return fmt.Sprintf("warning: instance %q's %%s anchor on this machine ends in %d days (2027-03-01); 'farcast device renew %s' renews it, from M3b.16", name, days, name)
	}
	ended := func(name string) string {
		return fmt.Sprintf("warning: instance %q's %%s anchor on this machine ended on 2027-03-01; 'farcast device renew %s' renews it, from M3b.16", name, name)
	}
	reads := observeConfigReads(t)
	for _, row := range []struct {
		name string
		now  time.Time
		want string // a format with the role's %s; "" for no line
	}{
		{"45 days and a second before", end.Add(-45*24*time.Hour - time.Second), ""},
		{"45 days before", end.Add(-45 * 24 * time.Hour), ends("atlas", 45)},
		{"at the end", end, ends("atlas", 0)},
		{"a second after", end.Add(time.Second), ended("atlas")},
	} {
		t.Run(row.name, func(t *testing.T) {
			setRouterNow(t, row.now)
			_, errOut, code := routerRun(t, dir, "version")
			got := warningLines(errOut)
			var want []string
			if row.want != "" {
				want = []string{fmt.Sprintf(row.want, "reader"), fmt.Sprintf(row.want, "writer")}
			}
			if code != 0 || strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("exit %d, warned\n%q\nwant\n%q", code, got, want)
			}
		})
	}

	t.Run("a hostile name, and records that give no line", func(t *testing.T) {
		dir := vectorConfigDir(t)
		hostile := "evil\x1b[2J\u202e"
		anchorRecord(t, dir, hostile, vectorCertIdentity(config.RouteNone, end, time.Time{}))
		// A record that does not parse, one whose identity is refused, and
		// one whose metadata.yaml is a FIFO, each near its anchor's end.
		anchorRecord(t, dir, "broken", vectorCertIdentity(config.RouteNone, end, time.Time{}))
		if err := os.WriteFile(filepath.Join(dir.InstancePath("broken"), "metadata.yaml"), []byte("name: [broken\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		noAnchor := vectorCertIdentity(config.RouteNone, end, time.Time{})
		noAnchor.Roles[0].AnchorNotAfter = time.Time{}
		anchorRecord(t, dir, "refused", noAnchor)
		anchorRecord(t, dir, "fifo", vectorCertIdentity(config.RouteNone, end, time.Time{}))
		fifos := fifoInPlaceOf(t, filepath.Join(dir.InstancePath("fifo"), "metadata.yaml"))
		setRouterNow(t, end.Add(-10*24*time.Hour))

		_, errOut := routerRunBounded(t, dir, fifos, "version")
		got := warningLines(errOut)
		q := strconv.Quote(hostile)
		want := fmt.Sprintf("warning: instance %s's reader anchor on this machine ends in 10 days (2027-03-01); 'farcast device renew %s' renews it, from M3b.16", q, q)
		if len(got) != 1 || got[0] != want {
			t.Errorf("warned %q; want the hostile name's line alone, quoted", got)
		}
		if strings.ContainsAny(errOut, "\x1b\u202e") {
			t.Error("stderr carries a character that acts on the terminal")
		}
	})

	if opened != 0 {
		t.Errorf("the router opened an identity store %d times", opened)
	}
	for _, p := range reads() {
		if strings.Contains(p, string(filepath.Separator)+"identity"+string(filepath.Separator)) {
			t.Errorf("the router read %s", filepath.Base(p))
		}
	}
}

// TestRouterWarnsEveryCommand: version, help, instances, world, a plan and
// a usage error each print the warning on stderr before anything else. The
// app's three command lines print nothing on stderr on a machine with
// nothing to warn of (TestTheAppsArgvIsTheCLIs).
func TestRouterWarnsEveryCommand(t *testing.T) {
	made := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	dir := vectorConfigDir(t)
	meta := installedInstance(t, dir, "atlas")
	meta.Endpoint = ""
	if err := dir.SaveInstanceMetadata("atlas", meta); err != nil {
		t.Fatal(err)
	}
	// lab has no reader yet, so 'reader init lab' makes one here and says
	// on stderr what to paste.
	lab := vectorMeta()
	lab.Name, lab.Reader = "lab", nil
	writeRecord(t, dir, lab)
	writePendingVector(t, dir, pendingVectorEntry{"comet", config.PendingInstall, config.PendingKeysMade, made})
	setRouterNow(t, made.Add(8*24*time.Hour))
	want := "warning: pending install \"comet\" has waited since 2026-11-01 (8 days); "
	for _, args := range [][]string{
		{"version"},
		{"help"},
		{"-o", "json", "instances"},
		{"-o", "json", "world", "atlas"},
		{"kernel", "deploy", "atlas", "--plan"},
		{"world"},
		// A command that writes on stderr as it runs: the warning comes
		// before it.
		{"reader", "init", "lab"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, errOut, _ := routerRun(t, dir, args...)
			if !strings.HasPrefix(errOut, want) {
				t.Errorf("stderr does not begin with the warning:\n%s", printable(errOut))
			}
			if args[0] == "reader" && !strings.Contains(errOut, "\nPaste this into Cloud Shell") {
				t.Errorf("reader init wrote nothing of its own on stderr; the row tests nothing:\n%s", printable(errOut))
			}
		})
	}
	t.Run("help before the command", func(t *testing.T) {
		_, errOut, code := routerRun(t, dir, "--help", "version")
		if code != 0 || errOut != "" {
			t.Errorf("--help: exit %d, stderr %q; want nothing, before the config is read", code, errOut)
		}
	})
}

// routerReadsAlone fails t unless reads, what the config package read of
// dir in one run through the router, are config.yaml and what the router
// itself reads before a command runs (routerWarnings, ADR 0024 M3b.12):
// each record's metadata.yaml and each pending entry's pending.yaml, once
// each. A second read of one is the command's.
func routerReadsAlone(t *testing.T, what string, dir config.Dir, reads []string) {
	t.Helper()
	seen := map[string]int{}
	for _, p := range reads {
		seen[p]++
		rel, err := filepath.Rel(dir.Path(), p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		router := err == nil && len(parts) == 3 &&
			((parts[0] == "instances" && parts[2] == "metadata.yaml") || (parts[0] == "pending" && parts[2] == "pending.yaml"))
		switch {
		case p == filepath.Join(dir.Path(), "config.yaml"):
		case router && seen[p] == 1:
		default:
			t.Errorf("%s read %s of the configuration directory; want its config.yaml and the router's one read of each record",
				what, printable(fmt.Sprintf("%q", filepath.Base(p))))
		}
	}
}
