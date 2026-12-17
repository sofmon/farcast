package rehearsal_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/rehearsal"
)

// TestSummarizeSaysTheIdentityWords (ADR 0024 M3b.12, T15): every word
// schema 3 added prints as itself, never as "other": the sixth section,
// its skip, credential_expired, the three alerts world raises, at_floor,
// and fallback_route, which is reserved.
func TestSummarizeSaysTheIdentityWords(t *testing.T) {
	summary := func(t *testing.T, doc []byte) string {
		t.Helper()
		var out bytes.Buffer
		if err := rehearsal.Summarize(bytes.NewReader(doc), &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	vector := func(t *testing.T, name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "cli", "testdata", "world", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, row := range []struct{ vector, want string }{
		{"healthy", "schema 3 "},
		{"healthy", "seal read · identity skipped (not_federated)\n"},
		{"fallback_route", "identity skipped (not_federated)\n"},
		{"certificate_route", "identity read\n"},
		{"identity_unreadable", "identity forbidden\n"},
		{"anchor_expired", "spend credential_expired · "},
		{"anchor_expired", "identity credential_expired\n"},
		{"anchor_expired", "alerts 1: anchor_expired (critical) 1\n"},
		{"anchor_expiring", "alerts 1: anchor_expiring (warning) 1\n"},
		{"unknown_provider", "alerts 1: unknown_provider (critical) 1\n"},
		{"at_floor", "at_floor (critical)"},
	} {
		if s := summary(t, vector(t, row.vector)); !strings.Contains(s, row.want) || strings.Contains(s, "other") {
			t.Errorf("%s: the summary lacks %q, or says other:\n%s", row.vector, row.want, s)
		}
	}
	reserved := summary(t, []byte(`{"schema":3,"sections":{},"alerts":[{"kind":"fallback_route","severity":"warning","title":"t"}]}`))
	if !strings.Contains(reserved, "alerts 1: fallback_route (warning) 1\n") {
		t.Errorf("the reserved alert:\n%s", reserved)
	}
	// A skip no CLI writes is still other.
	odd := summary(t, []byte(`{"schema":3,"sections":{"identity":{"read":false,"skipped":"not_today"}}}`))
	if !strings.Contains(odd, "identity skipped (other)") {
		t.Errorf("an unknown skip:\n%s", odd)
	}
}
