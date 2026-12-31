package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sofmon/farcast/datasphere"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/planck"
)

// The vectors of one install from its first screen to its release
// (testdata/replay). The FarSight app's tests run the whole wizard once
// against what farcast itself answers. The answers of its steps are the
// vectors under install/, plan/ and events/. Here are the ones that those do
// not have of the same install: what 'farcast instances' says of the machine
// after each step, the line that the setup prints in Cloud Shell, and the
// release of that instance, which plan/ has of another one in another region.
//
// TestReplayVectors writes them, and holds every document that the replay is
// given to one name, one project, one region and one limit.

// replayVectorFiles are the documents under testdata/replay, beside line.txt
// (TestEveryVectorFileIsProduced).
var replayVectorFiles = []string{
	"listed_shown", "listed_verified", "listed_installed",
	"release_plan", "release_result",
	"release_plan_not_counted", "release_refused",
	"release_plan_delete_data", "release_result_delete_data",
}

// replayRig is one machine at the vectors' clock, on which the app's own
// lines are run. Of the clouds only a release's is a fake: nothing else here
// opens one.
func replayRig(t *testing.T, dir config.Dir) appRig {
	t.Helper()
	setRouterNow(t, vectorNow)
	setFor(t, &routerRegistry, func() *Registry {
		reg := defaultRegistry()
		reg.byName["instances"] = instancesVectorCommand()
		reg.byName["release"] = &releaseCommand{now: vectorClock, openProvider: func(*config.InstanceMetadata, roleSource) (planck.Provider, error) {
			return &fakeProvider{}, nil
		}}
		return reg
	})
	return newAppRig(t, dir, "atlas")
}

// replayInstance records atlas in dir as its install left it, with a bucket
// that holds objects of the sizes given. With uncounted its reader cannot
// count them, and the writer can.
func replayInstance(t *testing.T, dir config.Dir, uncounted bool, sizes ...int) {
	t.Helper()
	of, meta := vectorPending(config.PendingVerified), planVectorMeta()
	meta.Region, meta.CostLimit, meta.Keepers, meta.Deployments = of.Region, of.CostLimit, nil, nil
	meta.Endpoint = "gke-0a1b2c." + of.Region + ".gke.goog"
	releaseVectorIdentity(meta)
	// The project is the operator's own, and the registry is where the
	// cluster is.
	meta.ProjectOrigin = of.ProjectOrigin
	meta.Registry.Prefix = strings.Replace(meta.Registry.Prefix, "europe-west4", of.Region, 1)
	meta.Reader.Repository = meta.Registry.Prefix
	writeRecord(t, dir, meta)
	releaseVectorKeys(t, dir)
	bucket := releaseVectorBucket(t, dir, nil, sizes...)
	if len(sizes) > 0 {
		vectorKeyring(t, dir)
	}
	if !uncounted {
		return
	}
	standIn := storageTokensDefault
	setFor(t, &storageTokensDefault, func(src roleSource) (datasphere.TokenSource, error) {
		bucket.mu.Lock()
		defer bucket.mu.Unlock()
		bucket.listErr = nil
		if src.Kind() != sourceWriter {
			bucket.listErr = errors.New("the reader's read failed")
		}
		return standIn(src)
	})
}

// refused runs the line key, which must end with exit 1, and returns the one
// document it prints.
func (r appRig) refused(t *testing.T, key string) []byte {
	t.Helper()
	var out, errb bytes.Buffer
	args := append([]string{"farcast"}, filled(t, r.argv[key], r.values)...)
	if code := run(context.Background(), args, noRead{t}, &out, &errb); code != 1 {
		t.Fatalf("%s: exit %d; want 1:\n%s", key, code, printable(out.String()+errb.String()))
	}
	eventLines(t, errb.String())
	return out.Bytes()
}

func TestReplayVectors(t *testing.T) {
	useVectorInstallStamp(t)
	usePlanVectorStamp(t)
	// Only the block that a release prints for the project's Owner names the
	// drawn IDs: it deletes them.
	check := func(t *testing.T, dir config.Dir, name string, got []byte) {
		t.Helper()
		secrets := vecCertSecrets(t)
		if strings.HasPrefix(name, "release_result") {
			secrets = []string{vecCertNumber, vecCertCondition}
		}
		quotesNoneOf(t, name, string(got), append(secrets, dir.Path()))
		checkVector(t, "replay", name, got)
	}

	// What the block prints as it ends, which the operator pastes back.
	checkVectorFile(t, "replay", "line.txt", []byte(m3b14cLine(t, vectorPending(config.PendingSetupShown), vecCertNumber)+"\n"))

	// The setup is shown, and then its line was checked with Google.
	for name, state := range map[string]config.PendingState{"listed_shown": config.PendingSetupShown, "listed_verified": config.PendingVerified} {
		t.Run(name, func(t *testing.T) {
			dir := vectorConfigDir(t)
			makeVectorPending(t, dir, vectorPending(state), true)
			check(t, dir, name, replayRig(t, dir).run(t, "instances", ""))
		})
	}

	// The whole of it was installed: the record is one that a real run of
	// 'install --confirm' wrote, and it lists as the one whose release
	// follows does.
	t.Run("listed_installed", func(t *testing.T) {
		r := newRunRig(t)
		r.edit(t, func(p *config.Pending) { p.CostLimit.Amount = 100 })
		stdout, stderr, code := r.confirm(t, nil)
		wholeResult(t, stdout, stderr, code)
		got := replayRig(t, r.dir).run(t, "instances", "")
		if n := bytes.Count(got, []byte(r.prov)); n != 1 {
			t.Fatalf("the listing names the test's provider %d times", n)
		}
		got = bytes.Replace(got, []byte(r.prov), []byte("gke"), 1)
		check(t, r.dir, "listed_installed", got)

		dir := vectorConfigDir(t)
		replayInstance(t, dir, false)
		if of := replayRig(t, dir).run(t, "instances", ""); !bytes.Equal(of, got) {
			t.Errorf("the instance that is released is listed as\n%s\nand the one that was installed as\n%s", of, got)
		}
	})

	// Its release: of an empty bucket; of one that holds data, which only the
	// confirm finds, since the reader could not count; and then with the data.
	t.Run("release", func(t *testing.T) {
		dir := vectorConfigDir(t)
		replayInstance(t, dir, false)
		app := replayRig(t, dir)
		app.plans(t, "release_plan")
		check(t, dir, "release_plan", app.run(t, "release_plan", ""))
		check(t, dir, "release_result", app.run(t, "release_confirm", ""))
	})
	t.Run("release_delete_data", func(t *testing.T) {
		dir := vectorConfigDir(t)
		replayInstance(t, dir, true, 10, 20)
		app := replayRig(t, dir)
		before := app.run(t, "instances", "")
		app.plans(t, "release_plan")
		check(t, dir, "release_plan_not_counted", app.run(t, "release_plan", ""))
		refusal := app.refused(t, "release_confirm")
		if kind, _ := envelopeOf(t, string(refusal)); kind != kindBucketHoldsData {
			t.Fatalf("the release ended with %s; want %s", kind, kindBucketHoldsData)
		}
		check(t, dir, "release_refused", refusal)
		if after := app.run(t, "instances", ""); !bytes.Equal(after, before) {
			t.Errorf("the refused release left the instance listed as\n%s\nit was\n%s", after, before)
		}
		app.plans(t, "release_plan_delete_data")
		check(t, dir, "release_plan_delete_data", app.run(t, "release_plan_delete_data", ""))
		check(t, dir, "release_result_delete_data", app.run(t, "release_confirm_delete_data", ""))
	})

	if os.Getenv(updateVectorsEnv) == "" { // else another test may still write what it reads
		oneInstall(t)
	}
}

// oneInstall holds each document that the app's replay is given to the same
// install: what a document says of the name, the project, the region and the
// limit in cents is atlas's; and what one step made is what the next speaks
// of. A vector that turns into another install's fails here, and not as a
// riddle in the app's tests.
func oneInstall(t *testing.T) {
	t.Helper()
	read := func(file string) map[string]any {
		raw, err := os.ReadFile(filepath.Join("testdata", file+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		return doc
	}
	// at is what stands in file under the path's words, a number being the
	// place in a list and "type=…" the fact of that type.
	at := func(file, path string) string {
		var v any = read(file)
		for _, word := range strings.Split(path, ".") {
			switch held := v.(type) {
			case map[string]any:
				v = held[word]
			case []any:
				kind, isFact := strings.CutPrefix(word, "type=")
				i := slices.IndexFunc(held, func(f any) bool { return isFact && f.(map[string]any)["type"] == kind })
				if !isFact {
					i, _ = strconv.Atoi(word)
				}
				if i < 0 || i >= len(held) {
					t.Errorf("%s has no %s in %s", file, word, path)
					return ""
				}
				v = held[i]
			}
		}
		switch v := v.(type) {
		case string:
			return v
		case float64:
			return strconv.Itoa(int(v))
		}
		t.Errorf("%s says nothing at %s", file, path)
		return ""
	}

	of := vectorPending(config.PendingVerified)
	name, project, region, limit := of.Name, of.Project, of.Region, fmt.Sprint(cents(of.CostLimit.Amount))
	said := map[string]map[string]string{
		"install/setup":           {"name": name, "project": project, "region": region, "cost_limit.cents": limit},
		"install/verified":        {"name": name},
		"plan/install":            {"bound.instance": name, "bound.target.project": project, "bound.target.region": region, "bound.facts.type=cost.limit_cents": limit},
		"install/result":          {"name": name, "region": region, "cost_limit.amount": "100"},
		"plan/install_abandon":    {"bound.instance": name, "bound.target.project": project, "bound.target.region": region},
		"install/abandon":         {"name": name},
		"replay/listed_shown":     {"pending.0.name": name},
		"replay/listed_verified":  {"pending.0.name": name},
		"replay/listed_installed": {"instances.0.name": name, "instances.0.region": region, "instances.0.cost_limit.cents": limit},
	}
	for _, plan := range []string{"release_plan", "release_plan_not_counted", "release_plan_delete_data"} {
		said["replay/"+plan] = map[string]string{"bound.instance": name, "bound.target.project": project, "bound.target.region": region}
	}
	for _, result := range []string{"release_result", "release_result_delete_data"} {
		said["replay/"+result] = map[string]string{"name": name, "project": project}
	}
	for file, words := range said {
		for path, want := range words {
			if got := at(file, path); got != want {
				t.Errorf("%s says %q at %s; the replay's install has %q", file, got, path, want)
			}
		}
	}
	for _, pair := range [][4]string{
		{"plan/install", "bound.facts.type=setup.sha256", "install/setup", "sha256"},
		{"plan/install_abandon", "bound.facts.type=teardown.sha256", "install/abandon", "teardown.sha256"},
		{"replay/release_plan", "bound.facts.type=teardown.sha256", "replay/release_result", "teardown.sha256"},
		{"replay/release_plan_delete_data", "bound.facts.type=teardown.sha256", "replay/release_result_delete_data", "teardown.sha256"},
	} {
		if planned, made := at(pair[0], pair[1]), at(pair[2], pair[3]); planned == "" || planned != made {
			t.Errorf("%s is of the text %s, and %s has %s", pair[0], planned, pair[2], made)
		}
	}
}
