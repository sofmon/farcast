package cli

import (
	"flag"
	"slices"
	"sort"
	"strings"
	"testing"
)

// m3b14dKeyClause is how a Usage names fallback 3's key since ADR 0024
// M3b.14, once its hard wrapping is collapsed (C21): the key the removed
// --credentials stored is now the Google-made key --google-made-key stages.
const m3b14dKeyClause = "credentials.yaml (the Google-made key 'farcast install --google-made-key' stored"

// TestNoUsageNamesTheRemovedCredentialsFlag (ADR 0024 M3b.14, C21): install
// takes no --credentials, so no Usage the CLI prints, a group's included,
// and no flag's help names it; and every Usage that says which file holds
// fallback 3's writer key names the flag that stores it now, the eight
// texts of map D's §1.5 and the writer's shared paragraph, writerUsage,
// in each command that prints it.
func TestNoUsageNamesTheRemovedCredentialsFlag(t *testing.T) {
	usages := map[string]string{}
	for _, c := range defaultRegistry().Commands() {
		m3b10eUsages(c, c.Name(), usages)
	}
	var naming []string
	for path, usage := range usages {
		flat := m3b10eFlat(usage)
		if strings.Contains(flat, "--credentials") {
			t.Errorf("%s's usage names --credentials, which install no longer takes", path)
		}
		if strings.Contains(flat, "credentials.yaml (the ") {
			naming = append(naming, path)
			if !strings.Contains(flat, m3b14dKeyClause) {
				t.Errorf("%s's usage names credentials.yaml's key other than as %q", path, m3b14dKeyClause)
			}
		}
	}
	sort.Strings(naming)
	want := []string{
		"build", "connect", "git-credential rm", "git-credential set", "kernel confirm", "kernel deploy", "kernel meter",
		"publish add", "publish budget", "publish rekey", "publish rm",
		"reader grant", "redeploy", "run", "storage deploy", "storage key pin", "storage key rotate",
	}
	if !slices.Equal(naming, want) {
		t.Errorf("the usages that name fallback 3's key file are %q; want %q", naming, want)
	}
	if !strings.Contains(m3b10eFlat(writerUsage), m3b14dKeyClause+", fallback 3)") {
		t.Errorf("writerUsage does not name the Google-made key's flag and route:\n%s", writerUsage)
	}
	var walk func(c Command, path string)
	walk = func(c Command, path string) {
		commandFlags(c).VisitAll(func(f *flag.Flag) {
			if strings.Contains(f.Usage, "--credentials") || f.Name == "credentials" {
				t.Errorf("%s's flag --%s names --credentials", path, f.Name)
			}
		})
		if g, ok := c.(*group); ok {
			for _, sub := range g.subs.Commands() {
				walk(sub, path+" "+sub.Name())
			}
		}
	}
	for _, c := range defaultRegistry().Commands() {
		walk(c, c.Name())
	}
}
