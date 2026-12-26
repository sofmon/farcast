package renewer

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"fmt"
	"maps"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/sitecert"
	"github.com/sofmon/farcast/technocore/kube"
)

// between stands between the renewer and everything outside. what is asked
// before and after each call. It may refuse it, or end the renewer as if its
// process were killed.
type between struct {
	cluster   Cluster
	authority Authority
	what      func(call string, after bool) error
}

func called[T any](b *between, call string, f func() (T, error)) (T, error) {
	var none T
	if err := b.what(call, false); err != nil {
		return none, err
	}
	v, err := f()
	if err != nil {
		return v, err
	}
	if err := b.what(call, true); err != nil {
		return none, err
	}
	return v, nil
}

func (b *between) GetSecret(ctx context.Context, ns, name string) (*kube.Secret, error) {
	return called(b, "get secret", func() (*kube.Secret, error) { return b.cluster.GetSecret(ctx, ns, name) })
}

func (b *between) PatchSecret(ctx context.Context, ns, name, version string, change map[string][]byte) (string, error) {
	return called(b, "patch secret", func() (string, error) { return b.cluster.PatchSecret(ctx, ns, name, version, change) })
}

func (b *between) GetConfigMap(ctx context.Context, ns, name string) (*kube.ConfigMap, error) {
	return called(b, "get status", func() (*kube.ConfigMap, error) { return b.cluster.GetConfigMap(ctx, ns, name) })
}

func (b *between) PatchConfigMap(ctx context.Context, ns, name, version string, change map[string]string) (string, error) {
	return called(b, "patch status", func() (string, error) { return b.cluster.PatchConfigMap(ctx, ns, name, version, change) })
}

func (b *between) Reach(ctx context.Context) error {
	_, err := called(b, "reach", func() (int, error) { return 0, b.authority.Reach(ctx) })
	return err
}

func (b *between) Order(ctx context.Context, hostname string, key *ecdsa.PrivateKey) ([][]byte, error) {
	return called(b, "order", func() ([][]byte, error) { return b.authority.Order(ctx, hostname, key) })
}

func (b *between) Revoke(ctx context.Context, certificate []byte) error {
	_, err := called(b, "revoke", func() (int, error) { return 0, b.authority.Revoke(ctx, certificate) })
	return err
}

// startBehind is a new process with what in between.
func (w *world) startBehind(what func(string, bool) error) {
	w.start()
	w.renewer.Cluster = &between{cluster: w.cluster, what: what}
	connect := w.renewer.Connect
	w.renewer.Connect = func(at authority.Authority, a order.Account) Authority {
		return &between{authority: connect(at, a), what: what}
	}
}

func lostAnswer(call string) error {
	if call == "order" || call == "revoke" || call == "reach" {
		return &order.Error{Problem: certstatus.NoWay}
	}
	return apiError(500)
}

// Everything is stopped once, at each call, in four ways. A rekey and a closed
// hostname come out right all the same.
func TestStoppedAtEachCall(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"killed before", "killed after", "refused", "answer lost"} {
		t.Run(way, func(t *testing.T) {
			t.Parallel()
			killed, after := strings.HasPrefix(way, "killed"), way == "killed after" || way == "answer lost"
			for k, some := 1, true; some; k++ {
				some = false
				in(t, func(w *world) {
					n, began := 0, time.Now()
					var what func(string, bool) error
					what = func(call string, is bool) error {
						// Later there is nothing left to do. And what follows a
						// read is what comes before the next call.
						if after != is || after && strings.HasPrefix(call, "get") || some || time.Since(began) > 25*time.Minute {
							return nil
						}
						if n++; n != k {
							return nil
						}
						some = true
						if killed {
							// Kubernetes starts it again, after some time.
							go func() {
								time.Sleep(10 * time.Second)
								w.mu.Lock()
								defer w.mu.Unlock()
								w.startBehind(what)
							}()
							runtime.Goexit()
						}
						return lostAnswer(call)
					}
					w.publish(second, "web")
					w.startBehind(what)
					w.after(settle + 3*every)
					w.unpublish(second)
					w.after(2 * every)
					w.rekey()
					w.after(45 * time.Minute)
					leaf := w.leaf(site, "web")
					if h := w.of(site); leaf == nil || h.State != certstatus.Good || h.Rekey != 1 || len(w.left()) != 0 {
						t.Errorf("call %d: there is a certificate: %v. The status says %+v and %+v", k, leaf != nil, h, w.left())
						return
					}
					for _, i := range w.authority.Issued() {
						if current := i.Serial.Cmp(leaf.SerialNumber) == 0; i.Revoked && current {
							t.Errorf("call %d: the one in use is revoked", k)
						}
					}
					if n := w.authority.Orders(); n > 4 {
						t.Errorf("call %d: %d orders", k, n)
					}
				})
			}
		})
	}
}

func TestStories(t *testing.T) {
	t.Parallel()
	for seed := range uint64(10) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			story(t, seed)
		})
	}
}

// story lets a day or so of accidents happen, and then nothing more. In the end
// every open hostname has its certificate, and what a rekey was for is revoked.
func story(t *testing.T, seed uint64) {
	t.Helper()
	r := rand.New(rand.NewPCG(seed, 0))
	in(t, func(w *world) {
		var told []string
		tell := func(f string, a ...any) {
			told = append(told, time.Now().UTC().Format("02 15:04:05 ")+fmt.Sprintf(f, a...))
		}
		w.authority.Lasts = 60 * time.Hour
		accounts := seed%2 == 1
		danger := 0.02
		var one sync.Mutex // of the two processes that there are for a while
		what := func(call string, after bool) error {
			one.Lock()
			defer one.Unlock()
			if r.Float64() > danger {
				return nil
			}
			if r.IntN(3) == 0 {
				tell("killed at %s, after it: %v", call, after)
				runtime.Goexit()
			}
			tell("%s goes wrong, after it: %v", call, after)
			return lostAnswer(call)
		}

		// must are the certificates that a rekey has to revoke, by application:
		// what is in the Secret of a published application, from before.
		type cert struct {
			hostname, app string
			*x509.Certificate
		}
		names, apps := []string{site, second, shop, "keep.example"}, []string{"web", "shop"}
		open := map[string]string{site: "web"}
		must := map[string]cert{}
		see := func() {
			for _, app := range apps {
				if !slices.Contains(slices.Collect(maps.Values(open)), app) {
					continue
				}
				for key, raw := range w.secret(app).Data {
					if !strings.HasSuffix(key, ".json") {
						continue
					}
					n, ok := readNote(raw)
					if !ok {
						t.Fatal("a note cannot be read")
					}
					for _, e := range n.Earlier {
						if c := e.parse(); e.Rekey < w.record.Rekey {
							must[c.SerialNumber.String()] = cert{n.Hostname, app, c}
						}
					}
					if c := w.leaf(n.Hostname, app); c != nil && n.Rekey < w.record.Rekey {
						must[c.SerialNumber.String()] = cert{n.Hostname, app, c}
					}
				}
			}
		}
		w.publish("keep.example", "shop")
		open["keep.example"] = "shop"
		w.startBehind(what)
		for range 60 {
			switch h := names[r.IntN(len(names))]; r.IntN(9) {
			case 0, 1:
				if open[h] == "" {
					open[h] = apps[r.IntN(2)]
					w.publish(h, open[h])
					tell("open %s at %s", h, open[h])
				} else {
					w.unpublish(h)
					delete(open, h)
					tell("close %s", h)
				}
			case 2:
				if r.IntN(3) == 0 {
					w.rekey()
					tell("rekey %d", w.record.Rekey)
				}
			case 3:
				w.dns.silent[h] = !w.dns.silent[h]
				tell("silent %s: %v", h, w.dns.silent[h])
			case 4:
				w.authority.Steps = r.IntN(200)
			case 5:
				if accounts && r.IntN(3) == 0 {
					w.account = w.newAccount()
					w.record.ACMEAccount = w.account.Address
					w.rekey()
					for h := range w.dns.account {
						w.dns.account[h] = w.account.Address
					}
					tell("a new account and rekey %d", w.record.Rekey)
				}
			case 6:
				if accounts && r.IntN(3) == 0 {
					w.cluster.status.Data[certstatus.Key] = "{"
					tell("the status is damaged")
				}
			}
			see()
			w.after(time.Duration(r.IntN(1500)) * time.Second)
			see()
			w.startBehind(what) // whatever was killed is started again
		}
		danger = 0
		clear(w.dns.silent)
		w.authority.Steps = 0
		w.startBehind(what)
		done := func() bool {
			for h := range open {
				if s := w.of(h); s.State != certstatus.Good || s.ToRevoke != 0 || s.Rekey != w.record.Rekey {
					return false
				}
			}
			for _, a := range w.status().Applications {
				if len(a.Closed) != 0 {
					return false
				}
			}
			return true
		}
		w.after(time.Hour)
		for i := 0; i < 24 && !done(); i++ {
			w.after(time.Hour)
		}

		wrong := func(f string, a ...any) {
			t.Errorf("%s\n%s", fmt.Sprintf(f, a...), strings.Join(told, "\n"))
		}
		keys := map[string][]string{}
		for h, app := range open {
			if leaf, s := w.leaf(h, app), w.of(h); leaf == nil || s.State != certstatus.Good || s.ToRevoke != 0 || s.Rekey != w.record.Rekey {
				wrong("%s at %s has a certificate: %v. The status says %+v", h, app, leaf != nil, s)
			} else {
				must[leaf.SerialNumber.String()] = cert{h, app, nil}
			}
			keys[app] = append(keys[app], sitecert.FilesOf(h).Key)
		}
		for _, i := range w.authority.Issued() {
			c, some := must[i.Serial.String()]
			switch {
			case !some:
			case c.Certificate == nil && i.Revoked:
				wrong("the one in use for %s is revoked", i.Hostname)
			case c.Certificate == nil || i.Revoked || !time.Now().Before(c.NotAfter):
			case i.Account == w.record.ACMEAccount || open[c.hostname] == c.app:
				wrong("%s at %s, number %s, is not revoked", c.hostname, c.app, i.Serial)
			}
		}
		for _, app := range apps {
			for key := range w.secret(app).Data {
				if strings.HasSuffix(key, ".key") && !slices.Contains(keys[app], key) {
					wrong("there is a key of nobody at %s", app)
				}
			}
		}
	})
}
