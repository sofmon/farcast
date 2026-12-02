package rehearsal_test

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/rehearsal"
)

// ADR 0024 M3b.7: every record names its routes, the rehearsal's too. Its
// identities are 2LO keys: the reader's uploaded one (fallback 2) and the
// writer's Google-made one (fallback 3), each the route alone; config
// accepts the record. A rehearsal directory made before M3b.7, whose record
// names no identity route, is refused on restart in its own words, as one
// made before ADR 0023 M2.4 is, and nothing in it is rewritten.

func TestTheRecordNamesItsRoutes(t *testing.T) {
	rig := startRig(t, rehearsal.Options{})
	meta, err := config.Dir(rig.ConfigDir).LoadInstanceMetadata(instance)
	if err != nil {
		t.Fatalf("load the record: %s", withoutPaths(err.Error()))
	}
	if _, err := config.CheckedIdentity(meta); err != nil {
		t.Fatalf("config refuses the rehearsal's identity: %s", withoutPaths(err.Error()))
	}
	var roles []string
	for _, r := range meta.Identity.Roles {
		roles = append(roles, r.Role+"="+string(r.Route))
		if r.Provider != "" || !r.AnchorNotAfter.IsZero() {
			t.Errorf("the %s role names a provider or an anchor", r.Role)
		}
	}
	slices.Sort(roles)
	if want := []string{"reader=uploaded_key", "writer=google_made_key"}; !slices.Equal(roles, want) {
		t.Errorf("the record names %v; want %v", roles, want)
	}
	id := meta.Identity
	if id.ProjectNumber != "" || id.Pool != "" || id.ReaderAccount != "" || id.WriterAccount != "" || id.NodeAccount != "" ||
		id.ConditionTitle != "" || len(id.Known) != 0 {
		t.Error("the rehearsal's identity holds more than the routes")
	}
}

func TestARehearsalMadeBeforeM3b7IsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "r")
	o := rehearsal.Options{Dir: dir, Home: t.TempDir()}
	first, err := rehearsal.Start(t.Context(), o)
	if err != nil {
		t.Fatalf("start the rehearsal: %s", withoutPaths(err.Error()))
	}
	t.Cleanup(func() { _ = first.Close() })
	if err := first.Close(); err != nil {
		t.Fatalf("close the rehearsal: %s", withoutPaths(err.Error()))
	}
	cfg := config.Dir(first.ConfigDir)
	meta, err := cfg.LoadInstanceMetadata(instance)
	if err != nil {
		t.Fatalf("load the record: %s", withoutPaths(err.Error()))
	}
	meta.Identity = nil
	if err := cfg.SaveInstanceMetadata(instance, meta); err != nil {
		t.Fatalf("save the record with no identity: %s", withoutPaths(err.Error()))
	}
	path := instanceFile(first, "metadata.yaml")
	recorded := readFile(t, path)

	again, err := rehearsal.Start(t.Context(), o)
	if err == nil {
		_ = again.Close()
		t.Fatal("a rehearsal whose record names no identity route started")
	}
	const want = "this rehearsal was made before ADR 0024 M3b.7 named its record's identity routes; start a new one in a new directory"
	if err.Error() != want {
		t.Errorf("refused\n got %q\nwant %q", withoutPaths(err.Error()), want)
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, recorded) {
		t.Errorf("a refused restart rewrote metadata.yaml (%v)", err != nil)
	}

	// The record given its routes back, the same directory starts again.
	meta.Identity = &config.Identity{Roles: []config.DeviceRole{
		{Role: config.RoleReader, Route: config.RouteUploadedKey}, {Role: config.RoleWriter, Route: config.RouteGoogleMadeKey},
	}}
	if err := cfg.SaveInstanceMetadata(instance, meta); err != nil {
		t.Fatalf("save the record with its routes: %s", withoutPaths(err.Error()))
	}
	second, err := rehearsal.Start(t.Context(), o)
	if err != nil {
		t.Fatalf("the restored record does not start: %s", withoutPaths(err.Error()))
	}
	if err := second.Close(); err != nil {
		t.Fatalf("close the restarted rehearsal: %s", withoutPaths(err.Error()))
	}
}

// absolutePath is an absolute path in a message.
var absolutePath = regexp.MustCompile(`(?:^|[\s"'(=:,])/[^\s"'(),]+`)

// withoutPaths is msg with every absolute path replaced, so a failure
// message may quote it.
func withoutPaths(msg string) string { return absolutePath.ReplaceAllString(msg, " <path>") }
