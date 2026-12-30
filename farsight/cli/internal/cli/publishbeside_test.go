package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
	tcdeploy "github.com/sofmon/farcast/technocore/deploy"
	"github.com/sofmon/farcast/technocore/kernel"
)

// Two commands on one instance at the same time. A command waits for minutes, and
// what it knows is old then.

// meanwhile runs other once, the first time that a command waits while when says
// yes.
func (r *publishRig) meanwhile(t *testing.T, when func() bool, other func()) {
	t.Helper()
	ran := false
	r.waited = func() {
		if !ran && when() {
			ran = true
			other()
		}
		r.partsLook(t)
	}
	t.Cleanup(func() {
		if !ran {
			t.Error("the command never waited, so nothing ran beside it")
		}
	})
}

func TestPublishAddWhileAnotherCommandRuns(t *testing.T) {
	other := []string{writeName, "https://" + otherHost}
	leads := func(t *testing.T, r *publishRig) func() bool {
		return func() bool { _, open := pathOf(r.routes(t), otherHost); return open }
	}
	// What looks left to the add is the instance's new account.
	t.Run("a new account", func(t *testing.T) {
		r := opened(t)
		before := r.routes(t).ACMEAccount
		r.meanwhile(t, leads(t, r), func() { r.mustRekey(t, "--account") })
		got := r.addAt(t, other, "--app", pubAppAt)
		if got.err != nil {
			t.Fatal(got.err)
		}
		now := r.routes(t).ACMEAccount
		ca, _ := r.authority(t, authority.Google)
		if now == before || ca.Closed(now) || !ca.Closed(before) || !r.hasAccount(t) {
			t.Errorf("the record names %s after %s. Closed: %v and %v", now, before, ca.Closed(now), ca.Closed(before))
		}
		keys, err := readAccountKeys(r.dir, writeName, now)
		if err != nil || keys.own == nil || len(keys.left) != 0 {
			t.Errorf("this machine has %+v, %v", keys, err)
		}
		for _, d := range printedAs[publishAddResult](t, got.stdout).DNS {
			if d.Record != "A" && !strings.Contains(d.Value, now) {
				t.Errorf("it shows %+v, and the instance's account is %s", d, now)
			}
		}
		r.isOpen(t, pubHost, otherHost)
	})
	t.Run("the hostname is closed again", func(t *testing.T) {
		r := opened(t)
		r.meanwhile(t, leads(t, r), func() {
			if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), other, nil); got.err != nil {
				t.Error(got.err)
			}
		})
		got := r.addAt(t, other, "--app", pubAppAt)
		if got.err == nil || got.stdout != "" || !strings.Contains(got.err.Error(), "another command has changed that since. 'farcast publish check") {
			t.Errorf("it ended with %v and printed %q", got.err, got.stdout)
		}
	})
	// besides runs other while the add starts the visitors' entrance.
	besides := func(t *testing.T, r *publishRig, other func()) {
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			if isWrite(q) && strings.HasSuffix(q.Path, "/deployments/"+deploy.Entrance) {
				r.before = nil
				other()
			}
			return 0, nil, false
		}
	}
	// The same command in a second terminal ends first. The site is open, and
	// nobody is to close it as a leftover.
	t.Run("the same command", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		besides(t, r, func() { r.mustAdd(t, addFlags...) })
		got := r.add(t, addFlags...)
		if got.err == nil || !errors.Is(got.err, errRecordMoved) {
			t.Fatalf("it ended with %v", got.err)
		}
		for _, wrong := range []string{"is not open", "publish rm", "$0.24", "may run by now"} {
			if strings.Contains(got.err.Error(), wrong) {
				t.Errorf("the site is open, and it says %q: %v", wrong, got.err)
			}
		}
		if !strings.Contains(got.err.Error(), pubURL+" leads to "+pubAppAt+" all the same") {
			t.Errorf("it says %v", got.err)
		}
		r.isOpen(t, pubHost)
	})
	t.Run("the same command, and then nobody can read the record", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		besides(t, r, func() {
			r.mustAdd(t, addFlags...)
			reads := 0
			r.before = func(q kubetest.Request) (int, []byte, bool) {
				if isWrite(q) || !strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
					return 0, nil, false
				}
				// The first read says that another command wrote it.
				if reads++; reads == 1 {
					return 0, nil, false
				}
				return failedAt(http.StatusInternalServerError)
			}
		})
		if got := r.add(t, addFlags...); got.err == nil || !strings.Contains(got.err.Error(), "this command did not open "+pubURL+": ") || strings.Contains(got.err.Error(), "publish rm") {
			t.Errorf("it ended with %v", got.err)
		}
	})
	// The other one began first and is still at work. It opens the site a moment
	// after this one stopped.
	t.Run("the same command, which opens it a moment later", func(t *testing.T) {
		r := newPublishRig(t).reserved(t)
		besides(t, r, func() {
			d := r.routes(t)
			next, err := d.Next()
			if err != nil {
				t.Fatal(err)
			}
			raw, err := next.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			r.record(t, string(raw))
		})
		got := r.add(t, addFlags...)
		if got.err == nil || !errors.Is(got.err, errRecordMoved) {
			t.Fatalf("it ended with %v", got.err)
		}
		if says := got.err.Error(); !strings.HasPrefix(says, "this command did not open "+pubURL+": ") || strings.Contains(says, "publish rm") || !strings.Contains(says, "'farcast publish check "+writeName+"' says whether it is open") {
			t.Errorf("it says %v", got.err)
		}
		if got := r.add(t, addFlags...); got.err != nil {
			t.Errorf("run again it ended with %v", got.err)
		}
		r.isOpen(t, pubHost)
	})
}

func failedAt(status int) (int, []byte, bool) {
	return status, fmt.Appendf(nil, `{"kind":"Status","apiVersion":"v1","status":"Failure","code":%d,"message":"no"}`, status), true
}

func TestPublishRmWhileAnotherCommandRuns(t *testing.T) {
	again := func(t *testing.T, r *publishRig) {
		t.Helper()
		r.reserved(t)
		r.mustAdd(t, addFlags...)
	}
	// The add opens the hostname while the rm waits for the renewer.
	for _, everything := range []bool{false, true} {
		t.Run(fmt.Sprintf("it opens the hostname again, everything %v", everything), func(t *testing.T) {
			r := opened(t)
			r.meanwhile(t, func() bool { return len(r.routes(t).Routes) == 0 }, func() { again(t, r) })
			flags, args := []string{"--yes"}, rmArgs
			if everything {
				flags, args = append(flags, "--everything"), []string{writeName}
			}
			got := r.run(t, output.ModeHuman, r.remover(t, flags...), args, nil)
			if got.err == nil || got.stdout != "" || strings.Contains(got.err.Error(), "The same command goes on") || !strings.Contains(got.err.Error(), "nobody knows whether it is still closed") {
				t.Errorf("it ended with %v and printed:\n%s", got.err, got.stdout)
			}
			r.isOpen(t, pubHost)
		})
	}
	// The hostname is closed already. The add comes in at the write of the record,
	// and then the record cannot be read any more.
	t.Run("nobody can read the record any more", func(t *testing.T) {
		r := opened(t)
		if got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil); got.err != nil {
			t.Fatal(got.err)
		}
		opens, blind := false, false
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			switch {
			case !opens && sentRecord(t, q) != nil:
				opens = true
				again(t, r)
				blind = true
			case blind && strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) && !isWrite(q):
				return failedAt(http.StatusInternalServerError)
			}
			return 0, nil, false
		}
		got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
		if !opens || got.err == nil || !strings.Contains(got.err.Error(), "nobody knows whether "+pubURL+" is closed: ") {
			t.Errorf("it ended with %v", got.err)
		}
	})
}

// Somebody stops the command right after the record is written. The site is
// closed, and what costs money still runs.
func TestPublishRmStoppedRightAfterTheRecord(t *testing.T) {
	for _, mode := range []output.Mode{output.ModeHuman, output.ModeJSON} {
		r := opened(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		r.before = func(q kubetest.Request) (int, []byte, bool) {
			d := sentRecord(t, q)
			if d == nil {
				return 0, nil, false
			}
			raw, err := d.Marshal()
			if err != nil {
				t.Error(err)
			}
			r.record(t, string(raw))
			cancel()
			return failedAt(http.StatusInternalServerError)
		}
		env, out, _ := testEnvBoth(r.dir, mode)
		if err := r.remover(t, "--yes").Run(ctx, env, rmArgs); err == nil || !strings.Contains(err.Error(), "The same command goes on from here") {
			t.Errorf("it ended with %v", err)
		}
		if r.copies(t, deploy.Entrance) != 1 {
			t.Fatal("the entrance does not run, so this tests nothing")
		}
		if mode == output.ModeJSON {
			if res := printedAs[publishRmResult](t, out.String()); !res.EntranceLeft {
				t.Errorf("the result is %+v", res)
			}
		} else if strings.Contains(out.String(), "$0.24") || !strings.Contains(out.String(), "The visitors' entrance and its load balancer may still run, and cost about ") {
			t.Errorf("it says:\n%s", out.String())
		}
		r.before = nil
		got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
		if got.err != nil || printedAs[publishRmResult](t, got.stdout).EntranceLeft || r.copies(t, deploy.Entrance) != 0 {
			t.Errorf("run again it ended with %v:\n%s", got.err, got.stdout)
		}
	}
}

// The entrance cannot be stopped. Everything else is done, and what still costs
// money is said.
func TestPublishRmThatCannotStopTheEntrance(t *testing.T) {
	r := opened(t)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if isWrite(q) && strings.HasSuffix(q.Path, "/deployments/"+deploy.Entrance) {
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
	got := r.run(t, output.ModeJSON, r.remover(t, "--yes"), rmArgs, nil)
	if got.err == nil || !strings.Contains(got.err.Error(), "stop the visitors' entrance") || !printedAs[publishRmResult](t, got.stdout).EntranceLeft {
		t.Errorf("it ended with %v:\n%s", got.err, got.stdout)
	}
}

// Without the record nobody knows whether anything was public, and the entrance
// that could tell cannot be read.
func TestPublishRmWithoutTheRecordAndTheEntrance(t *testing.T) {
	r := opened(t)
	r.s.Remove("v1", "ConfigMap", routes.Namespace, routes.ConfigMapName)
	// TechnoCore could tell too, and its checkpoint is gone as well.
	r.s.Remove("v1", "ConfigMap", tcdeploy.DefaultNamespace, kernel.DefaultCheckpointName)
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		if q.As == "writer" || !strings.HasSuffix(q.Path, "/deployments/"+deploy.Entrance) {
			return 0, nil, false
		}
		return failedAt(http.StatusInternalServerError)
	}
	for _, c := range []struct {
		flags, args, lines []string
	}{
		{[]string{"--everything"}, []string{writeName}, []string{"y\n"}},
		{[]string{"--everything", "--plan"}, []string{writeName}, nil},
		{nil, rmArgs, []string{"y\n"}},
	} {
		got := r.run(t, output.ModeHuman, r.remover(t, c.flags...), c.args, c.lines)
		if got.err == nil || !strings.Contains(got.err.Error(), "so nobody knows whether that is so") || strings.Contains(got.stdout, "Nothing was ever public") {
			t.Errorf("%v ended with %v and printed:\n%s", c.flags, got.err, got.stdout)
		}
	}
	if got := r.run(t, output.ModeHuman, r.remover(t, "--everything", "--yes"), []string{writeName}, nil); got.err != nil || r.copies(t, deploy.Entrance) != 0 {
		t.Errorf("with --yes it ended with %v", got.err)
	}
}

// A machine that lost its power between the two names of the key has it twice.
func TestPublishRekeyWithTheKeyUnderTwoNames(t *testing.T) {
	r := opened(t)
	data, _, err := r.dir.LoadPublicKey(writeName, config.PublicKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.dir.SavePublicKey(writeName, config.NewPublicKeyFile(authority.Google), data); err != nil {
		t.Fatal(err)
	}
	before := r.routes(t).ACMEAccount
	if res := r.mustRekey(t, "--account"); res.OldAccount != oldClosed || res.Account == before {
		t.Errorf("the result is %+v", res)
	}
	if files, err := r.dir.PublicKeys(writeName); err != nil || !slices.Equal(files, []string{config.PublicKeyFile}) {
		t.Errorf("the files are %v, %v", files, err)
	}
}

// The authority's answer about a test account got lost. Nobody can close that
// one, and farcast says so before its key goes.
func TestPublishSaysThatAnAccountHasNoAddress(t *testing.T) {
	r := opened(t)
	key, err := order.NewAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	saveAccount(t, r.dir, config.NewPublicKeyFile(authority.GoogleStaging), order.Account{Key: key})
	got := r.rekey(t, "--account")
	if got.err != nil || !strings.Contains(got.stderr, "began to open an account at the certificate authority "+authority.GoogleStaging) {
		t.Errorf("it ended with %v and said:\n%s", got.err, got.stderr)
	}
}

// A rekey that finishes another one says what became of the account in whose
// place the new one came.
func TestPublishRekeyThatFinishesSaysWhatBecameOfTheOldAccount(t *testing.T) {
	stopped := func(t *testing.T, r *publishRig, write int) {
		t.Helper()
		r.stopAt(write, func(kubetest.Request) {})
		if got := r.rekey(t, "--account"); got.err == nil {
			t.Fatal("it was not stopped")
		}
		r.before = nil
	}
	for name, c := range map[string]struct {
		before, between func(t *testing.T, r *publishRig)
		want, says      string
	}{
		"the authority answers": {want: oldClosed, says: "The old account is closed."},
		"the authority is silent": {want: oldSilent, says: "may still be open", between: func(t *testing.T, r *publishRig) {
			ca, _ := r.authority(t, authority.Google)
			silentAt(ca, "/acct/", http.StatusServiceUnavailable)
		}},
		"the old key is not here": {want: oldNoKey, says: "still open, because this machine does not have its key", before: func(t *testing.T, r *publishRig) { r.losesKey(t) }},
	} {
		for _, mode := range []output.Mode{output.ModeJSON, output.ModeHuman} {
			t.Run(fmt.Sprintf("%s, mode %v", name, mode), func(t *testing.T) {
				r := opened(t)
				if c.before != nil {
					c.before(t, r)
				}
				stopped(t, r, 2)
				if c.between != nil {
					c.between(t, r)
				}
				got := r.run(t, mode, r.rekeyer(t, "--account"), []string{writeName}, []string{"y\n"})
				if got.err != nil {
					t.Fatal(got.err)
				}
				if mode == output.ModeHuman && !strings.Contains(got.stdout, c.says) || mode == output.ModeJSON && printedAs[publishRekeyResult](t, got.stdout).OldAccount != c.want {
					t.Errorf("want %s, and it says:\n%s", c.want, got.stdout)
				}
				if c.want == oldNoKey && mode == output.ModeHuman && !strings.Contains(got.stderr, msgRekeyLeft) {
					t.Errorf("the question does not say it:\n%s", got.stderr)
				}
			})
		}
	}
	// The key files alone look the same after a first add that was stopped.
	t.Run("there was no account before", func(t *testing.T) {
		r := opened(t)
		data, _, err := r.dir.LoadPublicKey(writeName, config.PublicKeyFile)
		if err != nil {
			t.Fatal(err)
		}
		r.losesKey(t)
		if err := r.dir.SavePublicKey(writeName, config.NewPublicKeyFile(authority.Google), data); err != nil {
			t.Fatal(err)
		}
		if res := r.mustRekey(t, "--account"); res.OldAccount != "" {
			t.Errorf("the result is %+v", res)
		}
	})
}

// Nobody looked at the old account, because the record could not be read any more.
func TestPublishRekeyThatCouldNotLookAtTheOldAccount(t *testing.T) {
	r := opened(t)
	before := r.routes(t).ACMEAccount
	r.before = func(q kubetest.Request) (int, []byte, bool) {
		files, err := r.dir.PublicKeys(writeName)
		if err != nil {
			t.Error(err)
		}
		// The new key has its lasting name, so what follows is the look at the old
		// account.
		if len(files) == 2 && !slices.Contains(files, config.NewPublicKeyFile(authority.Google)) && strings.HasSuffix(q.Path, "/configmaps/"+routes.ConfigMapName) {
			return failedAt(http.StatusForbidden)
		}
		return 0, nil, false
	}
	got := r.rekey(t, "--account")
	ca, _ := r.authority(t, authority.Google)
	if got.err != nil || printedAs[publishRekeyResult](t, got.stdout).OldAccount != oldSilent || !strings.Contains(got.stderr, "nobody looked for accounts") || ca.Closed(before) {
		t.Errorf("it ended with %v, and the old account is closed: %v\n%s\n%s", got.err, ca.Closed(before), got.stdout, got.stderr)
	}
}

// The way out for a certificate that cannot be written: the first hostname of an
// application makes its Secret, so the others have to be closed too.
func TestPublishNamesEveryHostnameToClose(t *testing.T) {
	r := opened(t)
	stuck := func() {
		d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: r.routes(t).Revision, Account: r.routes(t).ACMEAccount,
			Hostnames: []certstatus.Hostname{{Hostname: pubHost, Namespace: "shop", Application: "web", State: certstatus.WaitingToRetry, Problem: certstatus.NoWrite,
				Day: planNow.UTC().Format(time.DateOnly), Orders: certstatus.OrdersADay}}}
		raw, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
	}
	says := func(want string) {
		t.Helper()
		stuck()
		for _, flags := range [][]string{{"--plan"}, {"--account", "--plan"}} {
			if got := r.run(t, output.ModeJSON, r.rekeyer(t, flags...), []string{writeName}, nil); got.err != nil || !strings.Contains(got.stdout, want) || strings.Contains(got.stdout, "orders of today") {
				t.Errorf("%v: %v, and the plan does not say %q:\n%s", flags, got.err, want, got.stdout)
			}
		}
	}
	says(fmt.Sprintf(msgStuckOne, writeName))
	if got := r.addAt(t, []string{writeName, "https://" + otherHost}, "--app", pubAppAt); got.err != nil {
		t.Fatal(got.err)
	}
	both := []string{otherHost, pubHost}
	slices.Sort(both)
	says(fmt.Sprintf(msgStuckMany, writeName, strings.Join(both, " and ")))
}

// The plain rekey is named as the first step only where it would run.
func TestPublishRekeyNamesThePlainOneFirst(t *testing.T) {
	for _, c := range []struct {
		failed certstatus.Problem
		first  bool
	}{{"", true}, {certstatus.Account, false}} {
		r := opened(t)
		h := certstatus.Hostname{Hostname: pubHost, Namespace: "shop", Application: "web", State: certstatus.Settling}
		if c.failed != "" {
			h.State, h.Problem, h.Failed = certstatus.WaitingToRetry, c.failed, c.failed
		}
		d := &certstatus.Document{Version: certstatus.Version, Looked: certstatus.At(r.now), Revision: r.routes(t).Revision, Account: r.routes(t).ACMEAccount,
			Hostnames: []certstatus.Hostname{h}, Applications: []certstatus.Application{{Namespace: "shop", Application: "web", StillGood: 1, GoodUntil: certstatus.At(r.now.AddDate(0, 0, 60))}}}
		raw, err := d.Marshal()
		if err != nil {
			t.Fatal(err)
		}
		r.configMap(routes.CertificatesConfigMap, certstatus.Key, string(raw))
		got := r.run(t, output.ModeHuman, r.rekeyer(t, "--account", "--plan"), []string{writeName}, nil)
		if got.err != nil || !strings.Contains(got.stdout+got.stderr, "The new account cannot revoke them") {
			t.Fatalf("%v\n%s\n%s", got.err, got.stdout, got.stderr)
		}
		if strings.Contains(got.stdout+got.stderr, fmt.Sprintf(msgSeenFirst, writeName)) != c.first {
			t.Errorf("after %q the plan says:\n%s\n%s", c.failed, got.stdout, got.stderr)
		}
	}
}
