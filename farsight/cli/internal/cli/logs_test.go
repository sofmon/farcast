package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/cluster"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	"github.com/sofmon/farcast/planck/translate"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

func TestLogsFindsTheAppWithoutBeingToldTheNamespace(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	env, out := testEnv(dir, output.ModeHuman)

	f := &fakeReader{
		deployments: map[string][]cluster.Workload{"my-platform": {appDeployment("my-platform", "api", 1, 1, "app")}},
		logsBody:    "hello from the app\n",
	}
	c := &logsCommand{lines: 200}
	c.newCluster = func(clusterRef) (logReader, error) { return f, nil }
	if err := c.Run(context.Background(), env, []string{"p43", "api"}); err != nil {
		t.Fatal(err)
	}
	if f.logged != "my-platform deployment/api" {
		t.Errorf("read %q, want the deployment in the namespace it was found in", f.logged)
	}
	// The application's own bytes, not wrapped in this CLI's envelope.
	if out.String() != "hello from the app\n" {
		t.Errorf("logs were reformatted: %q", out.String())
	}
}

func TestLogsRefusesToGuessBetweenTwoAppsWithTheSameName(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "one", "two")
	env, _ := testEnv(dir, output.ModeHuman)

	f := &fakeReader{deployments: map[string][]cluster.Workload{
		"one": {appDeployment("one", "api", 1, 1, "app")},
		"two": {appDeployment("two", "api", 1, 1, "app")},
	}}
	c := &logsCommand{lines: 200}
	c.newCluster = func(clusterRef) (logReader, error) { return f, nil }
	err := c.Run(context.Background(), env, []string{"p43", "api"})
	if err == nil {
		t.Fatal("logs picked one of two identically named applications")
	}
	if !strings.Contains(err.Error(), "--namespace") {
		t.Errorf("the error does not say how to disambiguate: %v", err)
	}
	if f.logged != "" {
		t.Errorf("it read %q anyway", f.logged)
	}
}

func TestLogsPassesTailFollowAndPrevious(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "my-platform")
	env, _ := testEnv(dir, output.ModeHuman)

	f := &fakeReader{deployments: map[string][]cluster.Workload{
		"my-platform": {appDeployment("my-platform", "api", 1, 1, "app")},
	}}
	for _, door := range []bool{false, true} {
		c := &logsCommand{lines: 25, follow: true, previous: true, door: door}
		c.newCluster = func(clusterRef) (logReader, error) { return f, nil }
		if err := c.Run(context.Background(), env, []string{"p43", "api"}); err != nil {
			t.Fatal(err)
		}
		if want := []any{25, true, true, door}; !slices.Equal(f.logArgs, want) {
			t.Errorf("log args = %v, want %v", f.logArgs, want)
		}
	}
}

// runLogs runs 'farcast logs' with flags against dir as farcast does, through
// its default seam, and returns what reached stdout and its error.
func runLogs(t *testing.T, dir config.Dir, app string, flags ...string) (string, error) {
	t.Helper()
	cmd := &logsCommand{}
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	cmd.SetFlags(fs)
	if err := fs.Parse(flags); err != nil {
		t.Fatal(err)
	}
	env, out, _ := testEnvBoth(dir, output.ModeHuman)
	err := cmd.Run(t.Context(), env, []string{readName, app})
	return out.String(), err
}

// ADR 0026 decision 5: the Pod of a published application carries the app's
// door as well. logs shows the application alone, --door the app's door
// alone, and the same after a crash.
func TestLogsShowTheApplicationOrTheAppsDoor(t *testing.T) {
	s := kubetest.New(t)
	dir, _ := readCommandsInstance(t, s, true)
	two := func(more map[string]any) []any {
		app, door := map[string]any{"name": "site"}, map[string]any{"name": translate.DoorContainer}
		for k, v := range more {
			app[k], door[k] = v, v
		}
		return []any{app, door}
	}
	s.Put(map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "site", "namespace": readNamespace},
		"spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": "site"}},
			"template": map[string]any{"spec": map[string]any{"containers": two(map[string]any{"image": readImage})}},
		},
	})
	s.Put(map[string]any{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]any{
			"name": "site-1", "namespace": readNamespace, "labels": map[string]any{"app": "site"},
			"annotations": map[string]any{
				kubetest.LogAnnotationPrefix + "site":                          "app now\n",
				kubetest.PreviousLogAnnotationPrefix + "site":                  "app before\n",
				kubetest.LogAnnotationPrefix + translate.DoorContainer:         "door now\n",
				kubetest.PreviousLogAnnotationPrefix + translate.DoorContainer: "door before\n",
			},
		},
		"spec": map[string]any{"containers": two(nil)},
	})
	for _, row := range []struct {
		flags []string
		want  string
	}{
		{nil, "app now\n"},
		{[]string{"--door"}, "door now\n"},
		{[]string{"--previous"}, "app before\n"},
		{[]string{"--door", "--previous"}, "door before\n"},
	} {
		if out, err := runLogs(t, dir, "site", row.flags...); err != nil || out != row.want {
			t.Errorf("logs %v = %q, %v; want %q alone", row.flags, out, err, row.want)
		}
	}
}

// ADR 0026: --door on an application that is not published says that it has
// none and what to run instead, and reads no log, the application's included.
func TestLogsRefuseTheAppsDoorWhereThereIsNone(t *testing.T) {
	s := kubetest.New(t)
	dir, _ := readCommandsInstance(t, s, true)
	for _, flags := range [][]string{{"--door"}, {"--door", "--follow"}, {"--door", "--previous"}} {
		out, err := runLogs(t, dir, readApp, flags...)
		if !errors.Is(err, cluster.ErrNoDoor) || out != "" {
			t.Fatalf("logs %v = %q, %v; want it refused", flags, out, err)
		}
		for _, want := range []string{readNamespace + "/" + readApp + " has no app's door", "only when 'farcast publish' opens it to the internet", "without --door"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("logs %v = %v; it does not say %q", flags, err, want)
			}
		}
	}
	for _, r := range s.Requests() {
		if strings.HasSuffix(r.Path, "/log") {
			t.Errorf("a refused --door read a log: %s?%s", r.Path, r.RawQuery)
		}
	}
}

// The usage text explains --door, and calls it what ADR 0026 calls it in
// full: FatLine and Concourse are doors too, so "the door" says nothing.
func TestLogsUsageNamesTheAppsDoor(t *testing.T) {
	u := strings.Join(strings.Fields((&logsCommand{}).Usage()), " ")
	if !strings.Contains(u, "--door reads the app's door") {
		t.Errorf("usage does not explain --door:\n%s", u)
	}
	if strings.Contains(u, "the door") {
		t.Errorf("usage says \"the door\" alone:\n%s", u)
	}
}

// ADR 0023 M2.4, A18-11: when no namespace's read finds the app, the error
// keeps every namespace's error in its chain, so the envelope finds a cluster
// sentinel in any of them, whichever namespace came first. Its text is what
// it was: each namespace's error after its name, joined by "; ". A 403 among
// them gets the reader's sentence (§8.1); this one is no Kubernetes Status.
func TestLogsKeepsEveryNamespacesErrorInTheChain(t *testing.T) {
	dir := config.Dir(t.TempDir())
	meteringInstance(t, dir, "p43", "one", "two")
	env, out := testEnv(dir, output.ModeHuman)

	unreachable := fmt.Errorf("list one: %w", kube.ErrUnreachable)
	forbidden := fmt.Errorf("list two: %w", tkube.ErrForbidden)
	f := &fakeReader{errs: map[string]error{"one": unreachable, "two": forbidden}}
	c := &logsCommand{lines: 200}
	c.newCluster = func(clusterRef) (logReader, error) { return f, nil }
	err := c.Run(context.Background(), env, []string{"p43", "api"})
	want := fmt.Sprintf("no application %q in farcast-system, one, two, and 2 namespaces could not be read (one: %v; two: %v); %s",
		"api", unreachable, forbidden, msgReaderIAMRefused)
	if err == nil || err.Error() != want {
		t.Fatalf("logs = %v\nwant %s", err, want)
	}
	for _, sentinel := range []error{kube.ErrUnreachable, tkube.ErrForbidden} {
		if !errors.Is(err, sentinel) {
			t.Errorf("%v does not match %v", err, sentinel)
		}
	}
	if f.logged != "" || out.Len() != 0 {
		t.Errorf("it read %q and wrote %q anyway", f.logged, out.String())
	}
}

// "deployment/datasphered" names nothing: the key holder is a StatefulSet, so
// the log target has to be built from the kind that was actually found.
func TestLogsTargetsTheKindItFound(t *testing.T) {
	for kind, want := range map[string]string{
		"Deployment":  "deployment/thing",
		"StatefulSet": "statefulset/thing",
	} {
		t.Run(kind, func(t *testing.T) {
			dir := config.Dir(t.TempDir())
			meteringInstance(t, dir, "p43", "apps")
			env, _ := testEnv(dir, output.ModeHuman)

			f := &fakeReader{deployments: map[string][]cluster.Workload{
				"apps": {workloadOf(kind, "apps", "thing", 1, 1, "app")},
			}}
			c := &logsCommand{lines: 10}
			c.newCluster = func(clusterRef) (logReader, error) { return f, nil }
			if err := c.Run(context.Background(), env, []string{"p43", "thing"}); err != nil {
				t.Fatal(err)
			}
			if f.logged != "apps "+want {
				t.Errorf("read %q, want %q", f.logged, "apps "+want)
			}
		})
	}
}

// Review finding R-3. The usage text says the cluster is CONFIGURED not to
// send logs to the provider's logging, which is the provider's read-back, and
// that a walk found it honoured (2026-11-24) — never that the provider does
// not receive them, which holds only as far as that walk saw (ADR 0019).
func TestLogsUsageDoesNotPresentTheReadBackAsObserved(t *testing.T) {
	u := strings.Join(strings.Fields((&logsCommand{}).Usage()), " ")
	if strings.Contains(u, "does not send them") {
		t.Errorf("usage states the provider's read-back as observed behaviour:\n%s", u)
	}
	for _, want := range []string{"configured not to send them to the provider's logging", "a walk on 2026-11-24 found honoured"} {
		if !strings.Contains(u, want) {
			t.Errorf("usage omits %q:\n%s", want, u)
		}
	}
}
