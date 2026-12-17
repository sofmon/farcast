package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.12, S12 and R5 for 'instances': the listing tells each
// instance's identity, the routes, the roles this machine holds keys for and
// its anchor's grade, by stats alone, and lists the pending installs and
// device adds from their pending.yaml, never the keys beside them.

// instancesListing is the part of 'instances -o json' these tests read.
type instancesListing struct {
	Schema    int `json:"schema"`
	Instances []struct {
		Name     string          `json:"name"`
		Reader   string          `json:"reader"`
		Identity *identityEntry  `json:"identity"`
		Error    *sectionProblem `json:"error"`
	} `json:"instances"`
	Pending []struct {
		Name  string          `json:"name"`
		Kind  string          `json:"kind"`
		State string          `json:"state"`
		Since string          `json:"since"`
		Stale bool            `json:"stale"`
		Error *sectionProblem `json:"error"`
	} `json:"pending"`
}

// fifoInPlaceOf replaces each file of paths that is there with a FIFO, and
// skips the test on a system with none. An open of a FIFO for reading
// blocks until a writer comes, so an open is a hang.
func fifoInPlaceOf(t *testing.T, paths ...string) []string {
	t.Helper()
	var made []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.Remove(p); err != nil {
			stepFailed(t, "os.Remove", err)
		}
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Skipf("no FIFO on this system: %s", printable(err.Error()))
		}
		made = append(made, p)
	}
	return made
}

// runInstancesBounded runs 'instances -o json' through the router, and
// fails t if it does not answer within 10 seconds: a FIFO among fifos
// would hold an open, and each is released so the test can end.
func runInstancesBounded(t *testing.T, dir config.Dir, fifos []string) []byte {
	t.Helper()
	done := make(chan []byte, 1)
	go func() {
		var out, errb bytes.Buffer
		run(context.Background(), []string{"farcast", "--config", dir.Path(), "-o", "json", "instances"}, strings.NewReader(""), &out, &errb)
		done <- out.Bytes()
	}()
	select {
	case out := <-done:
		return out
	case <-time.After(10 * time.Second):
		for _, p := range fifos {
			if w, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				_ = w.Close()
			}
		}
		select {
		case <-done:
			t.Fatal("instances opened a key: it blocked on a FIFO")
		case <-time.After(5 * time.Second):
			t.Fatal("instances is still blocked once the FIFOs were released")
		}
	}
	return nil
}

// TestInstancesOpensNoKey is the plan's (PLAN:778): with every key of
// this machine's identity stores a FIFO, and reader.key and
// credentials.yaml FIFOs too, 'instances' answers within its bound; the
// identity seam saw the store's open and RoleState alone, for a state; the
// config package read config.yaml, each record and each pending.yaml, the
// router's reads included, and nothing else; and each entry's identity is
// its routes, the roles held and its anchor's grade.
func TestInstancesOpensNoKey(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	_, atlas := statInstance(t, dir, "atlas", config.RouteCertificate, true)
	_, beacon := statInstance(t, dir, "beacon", config.RouteNone, true)
	lab := vectorMeta()
	lab.Name = "lab"
	writeRecord(t, dir, lab)
	if err := dir.SaveReaderKey("lab", []byte("not read"), []byte("not read")); err != nil {
		t.Fatal(err)
	}
	if err := saveInstallerKeyFile(dir, "lab"); err != nil {
		t.Fatal(err)
	}
	writePendingVector(t, dir, pendingVectorEntry{"comet", config.PendingInstall, config.PendingSetupShown, time.Now().Add(-time.Hour)})

	var keys []string
	for _, f := range []*certificateFixture{atlas, beacon} {
		for _, role := range []string{"reader", "writer"} {
			for _, file := range []string{"leaf.key", "anchor.key"} {
				keys = append(keys, filepath.Join(f.Dir, role, file))
			}
		}
	}
	keys = append(keys, filepath.Join(dir.InstancePath("lab"), "reader.key"), filepath.Join(dir.InstancePath("lab"), "credentials.yaml"))
	fifos := fifoInPlaceOf(t, keys...)
	if len(fifos) != 8 {
		t.Fatalf("%d keys were made FIFOs; want both of atlas's roles', beacon's reader's and lab's two files", len(fifos))
	}
	reads := observeConfigReads(t)

	out := runInstancesBounded(t, dir, fifos)
	var doc instancesListing
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal("instances printed no document")
	}
	want := map[string]identityEntry{
		"atlas":  {Routes: identityRoutes{Reader: "certificate", Writer: "certificate"}, Roles: []string{"reader", "writer"}, Anchor: anchorOK},
		"beacon": {Routes: identityRoutes{Reader: "certificate", Writer: "none"}, Roles: []string{"reader"}, Anchor: anchorOK},
		"lab":    {Routes: identityRoutes{Reader: "uploaded_key", Writer: "google_made_key"}, Roles: []string{"reader", "writer"}, Anchor: anchorNone},
	}
	for _, e := range doc.Instances {
		w, ok := want[e.Name]
		switch {
		case !ok:
			t.Errorf("instances listed %q", printable(e.Name))
		case e.Error != nil:
			t.Errorf("%s: an error of kind %s", e.Name, e.Error.Kind)
		case e.Identity == nil || e.Identity.Routes != w.Routes || !slices.Equal(e.Identity.Roles, w.Roles) || e.Identity.Anchor != w.Anchor:
			t.Errorf("%s: identity %+v; want %+v", e.Name, e.Identity, w)
		}
		delete(want, e.Name)
	}
	if len(want) != 0 {
		t.Errorf("instances did not list %d records", len(want))
	}
	if len(doc.Pending) != 1 || doc.Pending[0].Name != "comet" {
		t.Errorf("instances listed %d pending entries; want comet alone", len(doc.Pending))
	}

	wantCalls := append(certificateStateCalls(true), certificateStateCalls(false)...)
	if calls := log.Calls(); !slices.Equal(calls, wantCalls) {
		t.Errorf("the identity store saw %+v; want %+v", calls, wantCalls)
	}
	got := map[string]bool{}
	for _, p := range reads() {
		got[p] = true
	}
	wantReads := map[string]bool{
		filepath.Join(dir.Path(), "config.yaml"):                   true,
		filepath.Join(dir.InstancePath("atlas"), "metadata.yaml"):  true,
		filepath.Join(dir.InstancePath("beacon"), "metadata.yaml"): true,
		filepath.Join(dir.InstancePath("lab"), "metadata.yaml"):    true,
		filepath.Join(dir.PendingDir(), "comet", "pending.yaml"):   true,
	}
	for p := range got {
		if !wantReads[p] {
			rel, _ := filepath.Rel(dir.Path(), p)
			t.Errorf("instances read %s", rel)
		}
	}
	for p := range wantReads {
		if !got[p] {
			rel, _ := filepath.Rel(dir.Path(), p)
			t.Errorf("instances never read %s", rel)
		}
	}
	if n := len(fake.Requests()); n != 0 {
		t.Errorf("instances sent %d requests", n)
	}
}

// TestInstancesListsPending is R18a: every pending install and device add
// is listed with its kind, its state and when it began, stale at 7 days
// and not at 6 days 23 hours; one whose pending.yaml does not parse, holds
// a value config refuses, or is a FIFO is its name and its error,
// record_unreadable, naming the file by its relative path and no value of
// it; a symbolic link in pending/ fails the command, internal; and the
// human listing lists them, and says no instance is here yet with pending
// entries alone.
func TestInstancesListsPending(t *testing.T) {
	made := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	dir := vectorConfigDir(t)
	for _, e := range []pendingVectorEntry{
		{"alpha", config.PendingInstall, config.PendingKeysMade, made},
		{"bravo", config.PendingInstall, config.PendingSetupShown, made},
		{"charlie", config.PendingDeviceAdd, config.PendingCoordinatesReceived, made},
		{"delta", config.PendingDeviceAdd, config.PendingVerified, made},
		{"echo", config.PendingInstall, config.PendingKeysMade, made},
		{"foxtrot", config.PendingInstall, config.PendingKeysMade, made},
		{"golf", config.PendingInstall, config.PendingKeysMade, made},
	} {
		writePendingVector(t, dir, e)
	}
	pendingYAML := func(name string) string { return filepath.Join(dir.PendingDir(), name, "pending.yaml") }
	// echo does not parse; foxtrot holds a project config refuses, beside
	// its drawn IDs; golf is a FIFO.
	if err := os.WriteFile(pendingYAML("echo"), []byte("kind: [broken\nproject: "+vecPendingProject+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pendingYAML("foxtrot"))
	if err != nil {
		t.Fatal(err)
	}
	refused := bytes.Replace(raw, []byte("project: "+vecPendingProject), []byte("project: Proj-Planted-Value"), 1)
	if bytes.Equal(refused, raw) {
		t.Fatal("the fixture's pending.yaml names no project to change")
	}
	if err := os.WriteFile(pendingYAML("foxtrot"), refused, 0o600); err != nil {
		t.Fatal(err)
	}
	fifos := fifoInPlaceOf(t, pendingYAML("golf"))

	listAt := func(t *testing.T, now time.Time) instancesListing {
		t.Helper()
		env, out := testEnv(dir, output.ModeJSON)
		c := &instancesCommand{now: func() time.Time { return now }, stamp: func() buildStamp { return vectorStamp }}
		if err := c.Run(context.Background(), env, nil); err != nil {
			t.Fatalf("instances refused (kind %s)", kindOf(classified(err)))
		}
		for _, secret := range []string{vecPendingProject, vecPendingPool, vecPendingAccount, "Proj-Planted-Value", dir.Path()} {
			if bytes.Contains(out.Bytes(), []byte(secret)) {
				t.Errorf("the listing carries %q", printable(secret))
			}
		}
		var doc instancesListing
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatal("instances printed no document")
		}
		return doc
	}
	for _, at := range []struct {
		name  string
		after time.Duration
		stale bool
	}{
		{"6 days 23 hours", 7*24*time.Hour - time.Hour, false},
		{"7 days", 7 * 24 * time.Hour, true},
	} {
		t.Run(at.name, func(t *testing.T) {
			doc := listAt(t, made.Add(at.after))
			if len(doc.Instances) != 0 || doc.Schema != worldSchema {
				t.Errorf("schema %d, %d instances; want schema %d and none", doc.Schema, len(doc.Instances), worldSchema)
			}
			want := map[string][2]string{
				"alpha": {"install", "keys_made"}, "bravo": {"install", "setup_shown"},
				"charlie": {"device_add", "coordinates_received"}, "delta": {"device_add", "verified"},
			}
			errs := map[string]string{
				"echo":    "pending/echo/pending.yaml could not be parsed: a YAML syntax error at line 2, column 1",
				"foxtrot": "the pending record is not one farcast writes: project is not 6 to 30 of a-z, 0-9 and -, starting with a letter and not ending with -",
				"golf":    "pending/golf/pending.yaml is a symbolic link or not a file of its own: not a private directory or file of its own",
			}
			var names []string
			for _, p := range doc.Pending {
				names = append(names, p.Name)
				if w, ok := want[p.Name]; ok {
					if p.Error != nil || p.Kind != w[0] || p.State != w[1] || p.Since != "2026-11-01T09:00:00Z" || p.Stale != at.stale {
						t.Errorf("%s: %+v; want %s, %s, since 2026-11-01T09:00:00Z, stale %v", p.Name, p, w[0], w[1], at.stale)
					}
					continue
				}
				if w, ok := errs[p.Name]; !ok || p.Error == nil || p.Error.Kind != kindRecordUnreadable || p.Error.Message != w ||
					p.Kind != "" || p.State != "" || p.Since != "" || p.Stale {
					t.Errorf("%s: %+v; want record_unreadable, %q, and nothing else", p.Name, p, w)
				}
			}
			if !slices.Equal(names, []string{"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf"}) {
				t.Errorf("pending listed %v", names)
			}
		})
	}
	if fi, err := os.Lstat(fifos[0]); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		t.Error("the FIFO is gone")
	}

	t.Run("human", func(t *testing.T) {
		env, out := testEnv(dir, output.ModeHuman)
		c := &instancesCommand{now: func() time.Time { return made.Add(8 * 24 * time.Hour) }, stamp: func() buildStamp { return vectorStamp }}
		if err := c.Run(context.Background(), env, nil); err != nil {
			t.Fatal(err)
		}
		text := out.String()
		for _, want := range []string{
			"No instances on this machine yet.\n",
			"Pending installs and device adds (not yet instances):",
			"bravo              install      setup shown            2026-11-01 (8 days) · stale\n",
			"charlie            device add   coordinates received   2026-11-01 (8 days) · stale\n",
			"echo               record_unreadable: pending/echo/pending.yaml could not be parsed",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("the listing lacks %q:\n%s", want, text)
			}
		}
		if strings.Contains(text, "'farcast install' provisions one") {
			t.Errorf("the listing says no install began:\n%s", text)
		}
		var b strings.Builder
		hostile := instancesResult{Pending: []pendingEntry{{Name: "evil\x1b[2J", Kind: "install\u202e", State: "keys_made"},
			{Name: "bad\u009bname", Error: &sectionProblem{Kind: kindRecordUnreadable, Message: "x\u202ey"}}}}
		if err := hostile.Human(&b); err != nil {
			t.Fatal(err)
		}
		if !output.Printable(strings.ReplaceAll(b.String(), "\n", "")) {
			t.Errorf("the listing carries a character that acts on the terminal: %q", b.String())
		}
	})

	t.Run("a symbolic link in pending", func(t *testing.T) {
		if err := os.Symlink(t.TempDir(), filepath.Join(dir.PendingDir(), "link")); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(filepath.Join(dir.PendingDir(), "link")) })
		var out, errb bytes.Buffer
		code := run(context.Background(), []string{"farcast", "--config", dir.Path(), "-o", "json", "instances"}, strings.NewReader(""), &out, &errb)
		var env struct {
			Error struct {
				Kind    string `json:"kind"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(out.Bytes(), &env); err != nil || code != 1 {
			t.Fatalf("instances: exit %d; not an envelope", code)
		}
		if env.Error.Kind != kindInternal || !strings.Contains(env.Error.Message, "pending/link is a symbolic link") ||
			strings.Contains(env.Error.Message, dir.Path()) {
			t.Errorf("instances refused (kind %s) %q; want internal, naming pending/link", env.Error.Kind, printable(env.Error.Message))
		}
	})
}

// anchorMeta is a record named atlas whose roles are on routes, each
// certificate-route role's anchor ending at its end in ends (reader, then
// writer).
func anchorMeta(t *testing.T, writer config.Route, readerEnd, writerEnd time.Time) *config.InstanceMetadata {
	t.Helper()
	return vectorCertMeta(t, vectorCertIdentity(writer, readerEnd, writerEnd))
}

// TestAnchorGrades holds anchorEnds and anchorGrade to devicekey's
// boundaries, read from the record alone: ok until 45 days before the end,
// expiring from that instant up to the end itself, expired a second after
// it; the days left rounded up, and 0 at or after the end; the worst of two
// roles; and none where no role is on the certificate route, never graded
// from the zero NotAfter every fallback role holds.
func TestAnchorGrades(t *testing.T) {
	end := time.Date(2027, 3, 1, 12, 0, 0, 0, time.UTC)
	warn := end.Add(-45 * 24 * time.Hour)
	for _, row := range []struct {
		name  string
		now   time.Time
		grade string
		days  int
	}{
		{"45 days and a second before", warn.Add(-time.Second), anchorOK, 46},
		{"45 days before", warn, anchorExpiring, 45},
		{"a second before", end.Add(-time.Second), anchorExpiring, 1},
		{"at the end", end, anchorExpiring, 0},
		{"a second after", end.Add(time.Second), anchorExpired, 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			meta := anchorMeta(t, config.RouteNone, end, time.Time{})
			got := anchorEnds(meta, row.now)
			if len(got) != 1 || got[0].Role != config.RoleReader || !got[0].NotAfter.Equal(end) || got[0].Grade != row.grade || got[0].Days != row.days {
				t.Errorf("anchorEnds = %+v; want the reader, %s, %d days", got, row.grade, row.days)
			}
			if g := anchorGrade(meta, row.now); g != row.grade {
				t.Errorf("anchorGrade = %s; want %s", g, row.grade)
			}
		})
	}
	t.Run("the worst of two roles", func(t *testing.T) {
		now := end.Add(-10 * 24 * time.Hour)
		for _, row := range []struct {
			readerEnd, writerEnd time.Time
			grade                string
		}{
			{end.Add(300 * 24 * time.Hour), end, anchorExpiring},
			{end, end.Add(300 * 24 * time.Hour), anchorExpiring},
			{end.Add(300 * 24 * time.Hour), now.Add(-time.Second), anchorExpired},
			{now.Add(-time.Second), end, anchorExpired},
			{end.Add(300 * 24 * time.Hour), end.Add(300 * 24 * time.Hour), anchorOK},
		} {
			meta := anchorMeta(t, config.RouteCertificate, row.readerEnd, row.writerEnd)
			if g := anchorGrade(meta, now); g != row.grade {
				t.Errorf("reader ending %s, writer %s: %s; want %s", row.readerEnd.Format(time.DateOnly), row.writerEnd.Format(time.DateOnly), g, row.grade)
			}
			ends := anchorEnds(meta, now)
			if len(ends) != 2 || ends[0].Role != config.RoleReader || ends[1].Role != config.RoleWriter {
				t.Errorf("anchorEnds = %+v; want the reader, then the writer", ends)
			}
		}
	})
	t.Run("none on the fallback routes", func(t *testing.T) {
		meta := vectorMeta()
		if got := anchorEnds(meta, end); len(got) != 0 {
			t.Errorf("anchorEnds of the fallback routes = %+v", got)
		}
		if g := anchorGrade(meta, end); g != anchorNone {
			t.Errorf("anchorGrade of the fallback routes = %s; want none", g)
		}
		if g := anchorGrade(&config.InstanceMetadata{}, end); g != anchorNone {
			t.Errorf("anchorGrade of a record with no identity = %s; want none", g)
		}
	})
	t.Run("a far end", func(t *testing.T) {
		if d := daysUntil(time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)); d <= 0 {
			t.Errorf("daysUntil a far end = %d; want a positive count", d)
		}
	})
}

// TestInstancesIdentityEntry is the identity an entry carries: its anchor
// graded at the listing's time, and the roles this machine holds keys for
// per route, the certificate route's by RoleState, the uploaded reader key's
// by reader.key, the Google-made key's by credentials.yaml; an interrupted
// writer renewal still held, a reader-only device holding the reader alone;
// and a writer directory opened to others the entry's error, in fixed
// words naming no path.
func TestInstancesIdentityEntry(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	useCertificateSeams(t, fake)
	_, both := statInstance(t, dir, "both", config.RouteCertificate, true)
	statInstance(t, dir, "readeronly", config.RouteNone, true)
	_, interrupted := statInstance(t, dir, "interrupted", config.RouteCertificate, true)
	_, unsafe := statInstance(t, dir, "unsafe", config.RouteCertificate, true)
	statInstance(t, dir, "nokey", "", true) // the writer on google_made_key, no credentials.yaml
	if err := saveInstallerKeyFile(dir, "readeronly"); err != nil {
		t.Fatal(err)
	}
	withKey := vectorMeta()
	withKey.Name = "uploaded"
	writeRecord(t, dir, withKey)
	if err := dir.SaveReaderKey("uploaded", []byte("not read"), []byte("not read")); err != nil {
		t.Fatal(err)
	}
	noKeys := vectorMeta()
	noKeys.Name = "nokeys"
	writeRecord(t, dir, noKeys)
	if err := os.Rename(filepath.Join(interrupted.Dir, "writer"), filepath.Join(interrupted.Dir, "writer.next")); err != nil {
		stepFailed(t, "interrupt the writer's renewal", err)
	}
	if err := os.Chmod(filepath.Join(unsafe.Dir, "writer"), 0o755); err != nil {
		stepFailed(t, "open the writer directory to others", err)
	}
	// both's writer's anchor ends 30 days from the listing's time.
	now := time.Now().UTC().Truncate(time.Second)
	meta, err := dir.LoadInstanceMetadata("both")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	for i := range meta.Identity.Roles {
		if meta.Identity.Roles[i].Role == config.RoleWriter {
			meta.Identity.Roles[i].AnchorNotAfter = now.Add(30 * 24 * time.Hour)
		}
	}
	if err := dir.SaveInstanceMetadata("both", meta); err != nil {
		stepFailed(t, "dir.SaveInstanceMetadata", err)
	}
	_ = both

	env, out := testEnv(dir, output.ModeJSON)
	c := &instancesCommand{now: func() time.Time { return now }, stamp: func() buildStamp { return vectorStamp }}
	if err := c.Run(context.Background(), env, nil); err != nil {
		t.Fatal(err)
	}
	var doc instancesListing
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal("instances printed no document")
	}
	cert, fallback := identityRoutes{Reader: "certificate", Writer: "certificate"}, identityRoutes{Reader: "uploaded_key", Writer: "google_made_key"}
	want := map[string]identityEntry{
		"both":        {Routes: cert, Roles: []string{"reader", "writer"}, Anchor: anchorExpiring},
		"readeronly":  {Routes: identityRoutes{Reader: "certificate", Writer: "none"}, Roles: []string{"reader"}, Anchor: anchorOK},
		"interrupted": {Routes: cert, Roles: []string{"reader", "writer"}, Anchor: anchorOK},
		"nokey":       {Routes: identityRoutes{Reader: "certificate", Writer: "google_made_key"}, Roles: []string{"reader"}, Anchor: anchorOK},
		"uploaded":    {Routes: fallback, Roles: []string{"reader"}, Anchor: anchorNone},
		"nokeys":      {Routes: fallback, Roles: []string{}, Anchor: anchorNone},
	}
	for _, e := range doc.Instances {
		if e.Name == "unsafe" {
			wantMsg := `instance "unsafe"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`
			if e.Error == nil || e.Error.Kind != kindRecordUnreadable || e.Error.Message != wantMsg || e.Identity != nil {
				t.Errorf("unsafe: %+v; want record_unreadable, %q", e, wantMsg)
			}
			continue
		}
		w, ok := want[e.Name]
		if !ok || e.Error != nil || e.Identity == nil || e.Identity.Routes != w.Routes || !slices.Equal(e.Identity.Roles, w.Roles) ||
			e.Identity.Roles == nil || e.Identity.Anchor != w.Anchor {
			t.Errorf("%s: %+v (an error %v); want %+v", e.Name, e.Identity, e.Error != nil, w)
		}
		delete(want, e.Name)
	}
	if len(want) != 0 {
		t.Errorf("instances did not list %v", want)
	}
	if !bytes.Contains(out.Bytes(), []byte(`"roles":[]`)) {
		t.Error("an entry holding no role is not listed with roles []")
	}

	t.Run("human", func(t *testing.T) {
		env, out := testEnv(dir, output.ModeHuman)
		if err := c.Run(context.Background(), env, nil); err != nil {
			t.Fatal(err)
		}
		var line string
		for _, l := range strings.Split(out.String(), "\n") {
			if strings.HasPrefix(l, "both ") {
				line = l
			}
		}
		if !strings.HasSuffix(line, "granted · anchor expiring") {
			t.Errorf("both's row %q does not end with its anchor's grade", line)
		}
	})
}

// TestHeldRolesOpensTheStoreOnce: heldRoles and the reader's state share
// one open of the identity store (ADR 0024 M3b.12), and a pending
// directory's own identity/ is never looked at.
func TestHeldRolesOpensTheStoreOnce(t *testing.T) {
	dir := vectorConfigDir(t)
	fake := kubetest.NewFederation(t)
	log := useCertificateSeams(t, fake)
	statInstance(t, dir, "atlas", config.RouteCertificate, true)
	meta, err := dir.LoadInstanceMetadata("atlas")
	if err != nil {
		stepFailed(t, "dir.LoadInstanceMetadata", err)
	}
	held, reader, err := heldRoles(dir, "atlas", meta)
	if err != nil || !slices.Equal(held, []string{"reader", "writer"}) || reader != readerGranted {
		t.Errorf("heldRoles = %v, %q, an error %v; want both roles, granted", held, reader, err != nil)
	}
	if calls := log.Calls(); !slices.Equal(calls, certificateStateCalls(true)) {
		t.Errorf("the identity store saw %+v; want one open and each role's state", calls)
	}
	// A writer's state the store cannot tell, after an open that passed, is
	// the entry's error in stateRefused's fixed words, naming no path.
	for _, row := range []struct {
		name string
		err  error
		want string
	}{
		{"unsafe", fmt.Errorf("devicekey: /Users/someone/x/identity/writer: %w", devicekey.ErrUnsafeMode),
			`instance "atlas"'s identity store on this machine is readable by other accounts on this machine, or is not a private directory or plain file of its own`},
		{"anything else", errors.New("devicekey: /Users/someone/x/identity/writer is something new"),
			`instance "atlas"'s identity store on this machine could not be checked`},
	} {
		identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
			return roleStateStore{writer: row.err}, nil
		}
		if held, reader, err := heldRoles(dir, "atlas", meta); err == nil || err.Error() != row.want || held != nil || reader != "" {
			t.Errorf("%s: heldRoles = %v, %q, %v; want the entry's error %q", row.name, held, reader, err, row.want)
		}
	}
	// Refusing every other open: the fallback routes never reach the store.
	fallback := vectorMeta()
	identityOpener = func(string, kube.Identity, rolePurpose) (identityStore, error) {
		t.Error("heldRoles opened an identity store on the fallback routes")
		return nil, os.ErrNotExist
	}
	if held, reader, err := heldRoles(dir, "atlas", fallback); err != nil || len(held) != 0 || reader != "" {
		t.Errorf("heldRoles on the fallback routes with no key files = %v, %q, an error %v", held, reader, err != nil)
	}
}

// TestPendingErrorWords: pendingError says a pending.yaml's failure by
// recordError's rule: a file error by its system error alone, never the
// absolute path it carries; a parse failure by the kind of fault and its
// line; config's own refusals in its words; anything else as not parsed.
func TestPendingErrorWords(t *testing.T) {
	abs := "/Users/someone/.config/farcast/pending/comet/pending.yaml"
	var syntax error
	if err := yaml.Unmarshal([]byte("kind: [broken\n"), &struct{ Kind []string }{}); err != nil {
		syntax = err
	}
	if syntax == nil {
		t.Fatal("the fixture's YAML parsed")
	}
	for _, row := range []struct {
		name string
		err  error
		want string
	}{
		{"a file error", &fs.PathError{Op: "open", Path: abs, Err: syscall.EACCES}, "pending/comet/pending.yaml could not be read: permission denied"},
		{"a parse failure", fmt.Errorf("parse pending/comet/pending.yaml: %w", syntax), "pending/comet/pending.yaml could not be parsed: a YAML syntax error at line 1, column 7"},
		{"a record config refuses", fmt.Errorf("%w: state is not a pending state farcast writes", config.ErrPendingRecord), "the pending record is not one farcast writes: state is not a pending state farcast writes"},
		{"an unsafe path", fmt.Errorf("pending/comet is a symbolic link: %w", config.ErrUnsafePath), "pending/comet is a symbolic link: not a private directory or file of its own"},
		{"anything else", fmt.Errorf("something at %s", abs), "pending/comet/pending.yaml could not be parsed"},
	} {
		t.Run(row.name, func(t *testing.T) {
			if got := pendingError("comet", row.err).Error(); got != row.want {
				t.Errorf("%q; want %q", got, row.want)
			}
		})
	}
}

// roleStateStore is an identity store whose reader role is present and whose
// writer role's state is writer.
type roleStateStore struct {
	m3b7Store
	writer error
}

func (s roleStateStore) RoleState(r devicekey.Role) error {
	if r == devicekey.Writer {
		return s.writer
	}
	return nil
}
