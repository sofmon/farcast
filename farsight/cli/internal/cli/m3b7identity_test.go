package cli

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// ADR 0024 M3b.7, end to end: a read command on a record whose reader is on
// the certificate route reads the cluster as the federated reader, through
// openRole. ps opens this machine's identity store for a read and the
// reader's keys alone, exchanges the reader's leaf once at the reader's
// audience, impersonates the reader's account and no other, and every
// request the cluster saw is the reader's; credentials.yaml and reader.key
// are never read, and what was seeded comes back.
func TestCertificateRouteReadCommandReadsAsTheFederatedReader(t *testing.T) {
	s, fake, dir, meta, f, log := certificateReaderInstance(t, readName, config.RouteGoogleMadeKey, true, []string{readNamespace})
	seedReadCommands(t, s, dir, meta)
	reads := observeConfigReads(t)

	out, _, err := runRead(t, dir, readCommands()[0]) // ps
	if err != nil {
		t.Fatalf("ps refused (kind %s)", kindOf(classified(err)))
	}
	// What ps read, compared without printing it: on this route an API
	// server's refusal names the reader's account.
	var res psResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatal("ps printed no document")
	}
	if len(res.Apps) != 1 || res.Apps[0].Namespace != readNamespace || res.Apps[0].Name != readApp || res.Apps[0].Ready != 2 ||
		len(res.Unreadable) != 0 {
		t.Errorf("ps listed %d apps, %d unreadable; want the one seeded", len(res.Apps), len(res.Unreadable))
	}

	got := reads()
	for _, file := range []string{"credentials.yaml", "reader.key"} {
		if slices.Contains(got, filepath.Join(dir.InstancePath(readName), file)) {
			t.Errorf("ps read %s on the certificate route", file)
		}
	}
	want := []identityCall{{Op: "Open", Role: kube.Reader, Purpose: purposeRead}, {Op: "OpenForRead", Role: kube.Reader, Purpose: purposeRead}}
	if calls := log.Calls(); !slices.Equal(calls, want) {
		t.Errorf("the identity store saw %+v; want the reader's open and its keys' open for a read, once each", calls)
	}

	reqs := s.Requests()
	if len(reqs) == 0 {
		t.Fatal("ps sent nothing to the cluster")
	}
	for _, r := range reqs {
		if r.As != "reader" {
			t.Errorf("the cluster saw %s %s as %q; want only the reader", r.Method, r.Path, r.As)
		}
	}
	var exchanges, impersonations int
	for _, r := range fake.Requests() {
		switch r.Server {
		case "sts":
			exchanges++
			if len(r.PeerCertificates) != 1 || string(r.PeerCertificates[0]) != string(f.Reader.LeafDER()) || r.Form.Get("audience") != f.ReaderAudience {
				t.Error("an exchange presented something other than the reader's leaf at the reader's audience")
			}
		case "iam":
			impersonations++
			path, err := url.PathUnescape(r.Path)
			if err != nil || !strings.Contains(path, "/serviceAccounts/"+f.ReaderEmail+":generateAccessToken") {
				t.Error("an impersonation named an account other than the reader's")
			}
		default:
			t.Errorf("a request reached the federation's %s", r.Server)
		}
	}
	if exchanges != 1 || impersonations != 1 {
		t.Errorf("%d exchanges and %d impersonations; want one of each", exchanges, impersonations)
	}
	for _, sa := range fake.ServiceAccountTokens() {
		if sa.Email != f.ReaderEmail {
			t.Error("a token was issued for an account other than the reader's")
		}
	}
}
