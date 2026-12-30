package cli

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/shrike"
	"github.com/sofmon/farcast/technocore/kernel"
	"github.com/sofmon/farcast/technocore/usage"
)

// An instance that never published reads as it did before these commands looked
// at the public side, letter for letter. The file was made with the farcast from
// before that. Only what changes from run to run is left out of it.
func TestAnInstanceThatNeverPublishedReadsAsBefore(t *testing.T) {
	r := newPublishRig(t)
	r.configMap(kernel.DefaultProfilesName, kernel.ProfilesKey(), profilesFor(t, r.now, func(s *usage.Store) {
		s.Record(r.now, "shop/web", []usage.PodUsage{{Pod: "web-1", CPUMilli: 5, MemMiB: 20, RequestCPUMilli: 50, RequestMemMiB: 64}})
	}, nil))
	r.s.Put(map[string]any{"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{"name": "web-1", "namespace": "shop", "labels": map[string]any{"app.kubernetes.io/name": "web"},
			"annotations": map[string]any{kubetest.LogAnnotationPrefix + "web": "a line\n"}},
		"spec": map[string]any{"containers": []any{map[string]any{"name": "web"}}}})
	network := withFlags(t, &usageCommand{})
	monitor := shrikeServing(t, func(*shrike.Monitor) {})
	network.newDialer = func(context.Context, *Env, string) (streamDialer, func(), error) { return monitor, func() {}, nil }
	all := ""
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		for _, c := range []struct {
			name string
			cmd  Command
			args []string
		}{
			{"ps", withFlags(t, &psCommand{}), []string{writeName}},
			{"ps --all", withFlags(t, &psCommand{}, "--all"), []string{writeName}},
			{"costs", withFlags(t, &costsCommand{}), []string{writeName}},
			{"usage", network, []string{writeName}},
			{"logs", withFlags(t, &logsCommand{}), []string{writeName, "web"}},
		} {
			got := r.run(t, mode, c.cmd, c.args, nil)
			if got.err != nil {
				t.Fatalf("%s: %v", c.name, got.err)
			}
			all += "== " + c.name + "\n" + got.stdout + "-- stderr\n" + got.stderr
		}
	}
	all = regexp.MustCompile(`\b\d+[smhd]( ago\b|"| *\n)`).ReplaceAllString(all, "<age>$1")
	all = regexp.MustCompile(`(network_since":"|application, since )[-0-9T:. +Z]+[0-9Z]`).ReplaceAllString(all, "$1<began>")
	if host, err := os.Hostname(); err == nil {
		all = strings.ReplaceAll(all, host, "<replica>")
	}
	file := filepath.Join("testdata", "never-published.txt")
	if os.Getenv("FARCAST_UPDATE_VECTORS") == "1" {
		if err := os.WriteFile(file, []byte(all), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if all != string(want) {
		t.Errorf("it reads\n%s\nand read before\n%s", all, want)
	}
}
