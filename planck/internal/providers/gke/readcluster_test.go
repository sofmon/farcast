package gke

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/container/apiv1/containerpb"
	"google.golang.org/api/option"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/sofmon/farcast/planck"
)

// planck.ClusterReader (the install wizard's design, 5.6 and 11, W4): what a
// plan reads of the cluster a create would meet. The rows below are the
// contract, and both sides are held to them: ReadCluster's finding, and what
// CreateCluster does with the same cluster.

// readRow is one cluster as the cloud reports it, what ReadCluster says of
// it, and, for the two states a create refuses, the create's exact words.
type readRow struct {
	name    string
	state   clusterState
	absent  bool
	want    planck.ClusterFinding
	refused string
}

// readRows is every status of GKE's, one it does not have, and a running
// cluster under each logging config and node account that is not as asked.
func readRows() []readRow {
	const (
		otherAccount = "other-account@proj.iam.gserviceaccount.com"
		both         = "[SYSTEM_COMPONENTS WORKLOADS]"
		unsetLogs    = "unset (provider default: system and workloads)"
		whyLogs      = "it is running, but its logging config reads back as something other than system logs only"
		errorState   = `gke: cluster "demo" entered an error state`
	)
	running := func(edit func(*clusterState)) clusterState {
		st := clusterState{RawStatus: "RUNNING", Endpoint: "uid.us-central1.gke.goog", SystemLogsOnly: true,
			Logging: "[SYSTEM_COMPONENTS]", NodeServiceAccount: testNodeAccount}
		if edit != nil {
			edit(&st)
		}
		return st
	}
	logging := func(got string) string {
		return `gke: cluster "demo" is running but its logging config reads back as ` + got + `, not system logs only: ` +
			`its applications' output would be sent to the provider's logging, which FarCast refuses (ADR 0019)`
	}
	nodes := func(got string) string {
		return `gke: cluster "demo" is running but its nodes read back as running as ` + got + `, not the node account asked for: ` +
			`FarCast refuses a cluster whose nodes hold another identity (ADR 0024, D4)`
	}
	whyNodes := func(got string) string {
		return "it is running, but its nodes read back as running as " + got + ", not the node account asked for"
	}
	whyOthers := func(got string) string {
		return "it is being created or changed, and its nodes run as " + got + ", not the node account asked for"
	}
	// asAsked is a cluster in another status whose config is as asked, so
	// the status alone decides.
	asAsked := func(raw string) clusterState { return running(func(st *clusterState) { st.RawStatus = raw }) }
	other := func(why string) planck.ClusterFinding {
		return planck.ClusterFinding{State: planck.ClusterOther, Why: why}
	}
	foreign := func(why string) planck.ClusterFinding {
		return planck.ClusterFinding{State: planck.ClusterForeign, Why: why}
	}
	starting := planck.ClusterFinding{State: planck.ClusterStarting}
	failed := planck.ClusterFinding{State: planck.ClusterFailed, Why: "it is in an error state"}
	unknown := planck.ClusterFinding{State: planck.ClusterUnknown, Why: "it is in a state FarCast does not know"}
	return []readRow{
		{name: "absent", absent: true, want: planck.ClusterFinding{State: planck.ClusterAbsent}},
		{name: "running as asked", state: running(nil), want: planck.ClusterFinding{State: planck.ClusterAdoptable}},
		{name: "running, workloads' logs on", state: running(func(st *clusterState) { st.SystemLogsOnly, st.Logging = false, both }),
			want: other(whyLogs), refused: logging(both)},
		{name: "running, logging not reported", state: running(func(st *clusterState) { st.SystemLogsOnly, st.Logging = false, unsetLogs }),
			want: other(whyLogs), refused: logging(unsetLogs)},
		{name: "running, another node account", state: running(func(st *clusterState) { st.NodeServiceAccount = otherAccount }),
			want: foreign(whyNodes("another account")), refused: nodes("another account")},
		{name: "running, the default compute account", state: running(func(st *clusterState) { st.NodeServiceAccount = "default" }),
			want:    foreign(whyNodes("the project's default compute account")),
			refused: nodes("the project's default compute account")},
		// It says nothing of whose it is, so an install that asked for one is
		// not told that this one is another's.
		{name: "running, no node account reported", state: running(func(st *clusterState) { st.NodeServiceAccount = "" }),
			want:    other(whyNodes("no account (the cluster reports none)")),
			refused: nodes("no account (the cluster reports none)")},
		{name: "running, neither as asked", state: running(func(st *clusterState) {
			st.SystemLogsOnly, st.Logging, st.NodeServiceAccount = false, both, otherAccount
		}), want: foreign(whyNodes("another account")), refused: nodes("another account")},
		{name: "provisioning", state: asAsked("PROVISIONING"), want: starting},
		{name: "reconciling", state: asAsked("RECONCILING"), want: starting},
		// GKE reads a running cluster under maintenance as RECONCILING. One
		// whose nodes run as another account is another install's, and a
		// create waits on it only to refuse it once it runs.
		{name: "reconciling, another node account", state: running(func(st *clusterState) {
			st.RawStatus, st.NodeServiceAccount = "RECONCILING", otherAccount
		}), want: foreign(whyOthers("another account"))},
		{name: "provisioning, the default compute account", state: running(func(st *clusterState) {
			st.RawStatus, st.NodeServiceAccount = "PROVISIONING", "default"
		}), want: foreign(whyOthers("the project's default compute account"))},
		{name: "reconciling, no node account reported", state: running(func(st *clusterState) {
			st.RawStatus, st.NodeServiceAccount = "RECONCILING", ""
		}), want: starting},
		// What it will read back as is known only once it runs.
		{name: "provisioning, nothing reported yet", state: clusterState{RawStatus: "PROVISIONING"}, want: starting},
		{name: "stopping", state: asAsked("STOPPING"),
			want: planck.ClusterFinding{State: planck.ClusterStopping, Why: "it is being deleted"}},
		{name: "error", state: asAsked("ERROR"), want: failed, refused: errorState},
		{name: "degraded", state: asAsked("DEGRADED"), want: failed, refused: errorState},
		{name: "error, another node account", state: running(func(st *clusterState) {
			st.RawStatus, st.NodeServiceAccount = "ERROR", otherAccount
		}), want: foreign("it is in an error state, and its nodes run as another account, not the node account asked for"),
			refused: `gke: cluster "demo" is in an error state, and its nodes run as another account, not the node account asked for`},
		{name: "error, no node account reported", state: running(func(st *clusterState) {
			st.RawStatus, st.NodeServiceAccount = "ERROR", ""
		}), want: failed, refused: errorState},
		{name: "unspecified", state: asAsked("STATUS_UNSPECIFIED"), want: unknown},
		// A status newer than the client reads back as its number.
		{name: "a status the client has no name for", state: asAsked("99"), want: unknown},
	}
}

// ReadCluster says what the cluster under the spec's name is to a create,
// after one get and nothing else, and its words quote neither the account
// nor the status it read.
func TestReadClusterSaysWhatACreateWouldMeet(t *testing.T) {
	seen := map[string]bool{}
	for _, row := range readRows() {
		seen[row.state.RawStatus] = true
		t.Run(row.name, func(t *testing.T) {
			api := &fakeClient{states: []stateResult{{state: row.state, exists: !row.absent}}}
			got, err := newTestProvider(api).ReadCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount})
			if err != nil || got != row.want {
				t.Fatalf("ReadCluster = %+v, %v; want %+v", got, err, row.want)
			}
			if api.getCalls != 1 || api.created != nil || api.deleteCalls != 0 || api.opCalls != 0 {
				t.Errorf("ReadCluster made %d gets, create %v, %d deletes; want one get alone", api.getCalls, api.created != nil, api.deleteCalls)
			}
			why := map[planck.ClusterState]bool{planck.ClusterStopping: true, planck.ClusterFailed: true, planck.ClusterOther: true, planck.ClusterForeign: true, planck.ClusterUnknown: true}
			if (got.Why != "") != why[got.State] {
				t.Errorf("a cluster that is %s has the words %q", got.State, got.Why)
			}
			if strings.Contains(got.Why, "@") || row.state.RawStatus != "" && strings.Contains(got.Why, row.state.RawStatus) {
				t.Errorf("the words quote what the cloud sent: %q", got.Why)
			}
		})
	}
	for _, raw := range containerpb.Cluster_Status_name {
		if !seen[raw] {
			t.Errorf("no row reads a cluster that is %s, a status GKE's API has", raw)
		}
	}
}

// CreateCluster does with each cluster what ReadCluster says of it: it makes
// an absent one, returns an adoptable one as found, refuses a failed one, an
// other one and a foreign one that is not still being made, each by the
// sentinel of a cluster that was there before and the last by its own too, and
// waits on the rest, asking again.
func TestCreateClusterDoesWhatReadClusterSays(t *testing.T) {
	errAskedAgain := errors.New("the cloud was asked again")
	for _, row := range readRows() {
		t.Run(row.name, func(t *testing.T) {
			// The look-up and the first poll read the row; a second poll means
			// the create waited.
			found := stateResult{state: row.state, exists: !row.absent}
			api := &fakeClient{states: []stateResult{found, found, {err: errAskedAgain}}}
			c, err := newTestProvider(api).CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount})
			if made := api.created != nil; made != (row.want.State == planck.ClusterAbsent) {
				t.Errorf("CreateCluster asked for a cluster: %v, over one that reads %s", made, row.want.State)
			}
			switch {
			case row.want.State == planck.ClusterAdoptable:
				if err != nil || c == nil || c.Created || c.Status != planck.StatusRunning || !c.SystemLogsOnly || c.Endpoint != row.state.Endpoint {
					t.Errorf("CreateCluster = %v, %v; want the cluster as found", c, err)
				}
			case row.refused != "":
				if c != nil || err == nil || err.Error() != row.refused {
					t.Errorf("CreateCluster = %v, %v\nwant it refused with %q", c, err, row.refused)
				}
				if foreign := row.want.State == planck.ClusterForeign; errors.Is(err, planck.ErrClusterForeign) != foreign {
					t.Errorf("the refusal matches ErrClusterForeign: %t, for one that is %s", !foreign, row.want.State)
				}
				if !errors.Is(err, planck.ErrClusterFound) {
					t.Error("the refusal does not say that the cluster was there before")
				}
			default:
				if c != nil || !errors.Is(err, errAskedAgain) || api.getCalls != 3 {
					t.Errorf("CreateCluster = %v, %v after %d gets; want it still waiting", c, err, api.getCalls)
				}
			}
			starting := mapStatus(row.state.RawStatus) == planck.StatusProvisioning
			if (row.refused != "") != (row.want.State == planck.ClusterFailed || row.want.State == planck.ClusterOther || row.want.State == planck.ClusterForeign && !starting) {
				t.Errorf("the row's refusal %q does not fit its state, %s", row.refused, row.want.State)
			}
		})
	}
}

// A cluster that the call itself made is its caller's, whatever it reads back
// as: a create refuses it in the same words as any other, and marks it neither
// as another's nor as found, or its caller would leave it to bill.
func TestCreateClusterNeverCallsItsOwnClusterAnothers(t *testing.T) {
	refused := 0
	for _, row := range readRows() {
		if row.refused == "" {
			continue
		}
		refused++
		t.Run(row.name, func(t *testing.T) {
			making := stateResult{state: clusterState{RawStatus: "PROVISIONING"}, exists: true}
			api := &fakeClient{states: []stateResult{{}, making, {state: row.state, exists: true}}}
			c, err := newTestProvider(api).CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount})
			if api.created == nil || c != nil || err == nil || err.Error() != row.refused {
				t.Fatalf("CreateCluster made one: %t, and returned %v, %v\nwant it refused with %q", api.created != nil, c, err, row.refused)
			}
			if errors.Is(err, planck.ErrClusterForeign) || errors.Is(err, planck.ErrClusterFound) {
				t.Errorf("the refusal of the call's own cluster says foreign %t, found %t; want neither",
					errors.Is(err, planck.ErrClusterForeign), errors.Is(err, planck.ErrClusterFound))
			}
		})
	}
	if refused == 0 {
		t.Error("no row is a cluster that a create refuses")
	}
}

// A cluster that was there and is gone ends the wait: nothing would bring it
// up. One this call asked for may take a while to be seen.
func TestCreateClusterStopsWaitingForAClusterThatWasDeleted(t *testing.T) {
	stopping := stateResult{state: clusterState{RawStatus: "STOPPING", NodeServiceAccount: testNodeAccount}, exists: true}
	starting := stateResult{state: clusterState{RawStatus: "PROVISIONING"}, exists: true}
	errAskedAgain := errors.New("the cloud was asked again")
	for name, row := range map[string]struct {
		states []stateResult
		gone   bool
	}{
		"found being deleted":                     {[]stateResult{stopping, stopping, {}, {err: errAskedAgain}}, true},
		"found, and gone before the first poll":   {[]stateResult{starting, {}, {err: errAskedAgain}}, true},
		"asked for, seen, and deleted by another": {[]stateResult{{}, {}, starting, {}, {err: errAskedAgain}}, true},
		"asked for, and not seen yet":             {[]stateResult{{}, {}, {}, {err: errAskedAgain}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			api := &fakeClient{states: row.states}
			c, err := newTestProvider(api).CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount})
			if c != nil || err == nil || errors.Is(err, errAskedAgain) == row.gone {
				t.Fatalf("CreateCluster = %v, %v; want it to end by itself: %t", c, err, row.gone)
			}
			if row.gone && err.Error() != `gke: cluster "demo" was deleted while this run waited for it` {
				t.Errorf("it ended with %q", err)
			}
		})
	}
}

// What ends a wait over a cluster that was there before it, whose nodes run as
// another account, leaves planck's mark: whoever reads it must not take the
// cluster for its own. One that this call asked for gets none.
func TestCreateClusterMarksAForeignClusterItStoppedWaitingFor(t *testing.T) {
	foreign := func(raw string) stateResult {
		return stateResult{state: clusterState{RawStatus: raw, NodeServiceAccount: "someone@proj.iam.gserviceaccount.com"}, exists: true}
	}
	own := stateResult{state: clusterState{RawStatus: "PROVISIONING", NodeServiceAccount: testNodeAccount}, exists: true}
	errCut := errors.New("the connection was lost")
	for name, row := range map[string]struct {
		states []stateResult
		marked bool
	}{
		"being made":                             {[]stateResult{foreign("PROVISIONING"), foreign("PROVISIONING"), {err: errCut}}, true},
		"under maintenance":                      {[]stateResult{foreign("RECONCILING"), foreign("RECONCILING"), {err: errCut}}, true},
		"its own, there before":                  {[]stateResult{own, own, {err: errCut}}, false},
		"foreign once and its own at last":       {[]stateResult{foreign("PROVISIONING"), foreign("PROVISIONING"), own, {err: errCut}}, false},
		"asked for by this call, whatever it is": {[]stateResult{{}, foreign("PROVISIONING"), {err: errCut}}, false},
	} {
		t.Run(name+", a poll that failed", func(t *testing.T) {
			_, err := newTestProvider(&fakeClient{states: row.states}).CreateCluster(context.Background(), planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount})
			if !errors.Is(err, errCut) || errors.Is(err, planck.ErrClusterForeign) != row.marked {
				t.Errorf("CreateCluster ended with %v; want the poll's error, marked %t", err, row.marked)
			}
		})
		t.Run(name+", stopped", func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			p := newTestProvider(&fakeClient{states: row.states})
			p.pollInterval = time.Hour
			polls := 0
			spec := planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount, Progress: func(c planck.CreateProgress) {
				if c.Step != planck.CreateWaiting {
					return
				}
				if polls++; polls == 1 {
					stop()
				}
			}}
			_, err := p.CreateCluster(ctx, spec)
			want := row.marked || name == "foreign once and its own at last" // it was stopped at the first look
			if !errors.Is(err, context.Canceled) || errors.Is(err, planck.ErrClusterForeign) != want {
				t.Errorf("CreateCluster ended with %v; want it cancelled, marked %t", err, want)
			}
			if err != nil && strings.Contains(err.Error(), "@") {
				t.Errorf("the words name an account: %v", err)
			}
		})
	}
}

// A spec a create refuses is refused by the read in the same words, before
// the client is built, so a plan cannot pass what the create would not take.
func TestReadClusterRefusesTheSpecsACreateRefuses(t *testing.T) {
	orig := newClient
	t.Cleanup(func() { newClient = orig })
	built := 0
	newClient = func(planck.Config) (clusterAPI, error) {
		built++
		return &fakeClient{states: []stateResult{{err: errors.New("the cloud was asked")}}}, nil
	}
	for name, spec := range map[string]planck.ClusterSpec{
		"no name":                   {NodeServiceAccount: testNodeAccount},
		"a bad name":                {Name: "Bad_Name", NodeServiceAccount: testNodeAccount},
		"no node account":           {Name: "demo"},
		"another project's account": {Name: "demo", NodeServiceAccount: "node-account@other.iam.gserviceaccount.com"},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(planck.Config{Project: "proj", Tokens: unusedTokens{}})
			if err != nil {
				t.Fatal(err)
			}
			r, ok := p.(planck.ClusterReader)
			if !ok {
				t.Fatal("the GKE provider must satisfy planck.ClusterReader")
			}
			_, created := p.CreateCluster(context.Background(), spec)
			got, err := r.ReadCluster(context.Background(), spec)
			if created == nil || err == nil || err.Error() != created.Error() || got != (planck.ClusterFinding{}) {
				t.Errorf("ReadCluster = %+v, %v\nwant no finding, and the create's refusal, %v", got, err, created)
			}
		})
	}
	if built != 0 {
		t.Errorf("the client was built %d times for specs that are refused", built)
	}
}

// clusterServer is a loopback ClusterManager that answers GetCluster alone,
// with a cluster or an error, and records the name each call asked for.
type clusterServer struct {
	containerpb.UnimplementedClusterManagerServer
	cluster *containerpb.Cluster
	err     error
	asked   []string
}

func (s *clusterServer) GetCluster(_ context.Context, in *containerpb.GetClusterRequest) (*containerpb.Cluster, error) {
	s.asked = append(s.asked, in.GetName())
	if s.err != nil {
		return nil, s.err
	}
	return s.cluster, nil
}

// loopbackProvider is a provider of the project "proj" whose real client
// talks to srv over loopback gRPC, with tokens from src.
func loopbackProvider(t *testing.T, srv *clusterServer, src planck.TokenSource) *provider {
	t.Helper()
	quietGoogleEnvironment(t)
	cert, pool := loopbackTLS(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})))
	containerpb.RegisterClusterManagerServer(g, srv)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)
	c, err := dialCluster(planck.Config{Project: "proj", Tokens: src},
		option.WithEndpoint(lis.Addr().String()),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}))),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.svc.Close() })
	return newTestProvider(c)
}

// Over the wire, the read asks for one cluster by its full name, in the
// spec's region or else the provider's default, and the cluster FarCast asks
// for reads back as one a create would take.
func TestReadClusterAsksForTheClusterInTheSpecsRegion(t *testing.T) {
	asAsked := buildCluster(createInput{Name: "demo", Autopilot: true, PrivateControlPlane: true, NodeServiceAccount: testNodeAccount})
	asAsked.Status = containerpb.Cluster_RUNNING
	for location, want := range map[string]string{
		"europe-west4": "projects/proj/locations/europe-west4/clusters/demo",
		"":             "projects/proj/locations/us-central1/clusters/demo",
	} {
		srv := &clusterServer{cluster: asAsked}
		p := loopbackProvider(t, srv, &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}}})
		got, err := p.ReadCluster(t.Context(), planck.ClusterSpec{Name: "demo", Location: location, NodeServiceAccount: testNodeAccount})
		if err != nil || got != (planck.ClusterFinding{State: planck.ClusterAdoptable}) {
			t.Errorf("in %q: ReadCluster = %+v, %v; want it adoptable", location, got, err)
		}
		if !slices.Equal(srv.asked, []string{want}) {
			t.Errorf("in %q: the read asked for %q; want one read of %q", location, srv.asked, want)
		}
	}
}

// A read the cloud answers with an error keeps the words the create's
// look-up gives the same error, the caller's account withheld, and its gRPC
// code. Only PERMISSION_DENIED and UNAUTHENTICATED match planck's sentinels,
// each its own. NOT_FOUND is a cluster that is not there.
func TestReadClusterKeepsTheClientsErrorAndNamesARefusal(t *testing.T) {
	spec := planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount}
	for _, row := range []struct {
		code                    codes.Code
		forbidden, unauthorized bool
	}{
		{code: codes.PermissionDenied, forbidden: true},
		{code: codes.Unauthenticated, unauthorized: true},
		{code: codes.InvalidArgument},
		{code: codes.FailedPrecondition},
		{code: codes.ResourceExhausted},
		{code: codes.Internal},
	} {
		t.Run(row.code.String(), func(t *testing.T) {
			srv := &clusterServer{err: status.Error(row.code, "refused for "+m3b12dAccount)}
			p := loopbackProvider(t, srv, &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}}})
			got, err := p.ReadCluster(t.Context(), spec)
			if err == nil || got != (planck.ClusterFinding{}) {
				t.Fatalf("ReadCluster = %+v, %v; want no finding and an error", got, err)
			}
			want := `gke: look up cluster "demo": rpc error: code = ` + row.code.String() + ` desc = refused for ` + msgAccountWithheld
			_, created := p.CreateCluster(t.Context(), spec)
			if err.Error() != want || created == nil || created.Error() != want {
				t.Errorf("ReadCluster = %q\nand CreateCluster = %v\nwant both %q", err, created, want)
			}
			if c := status.Code(err); c != row.code {
				t.Errorf("the error's code is %s; want %s", c, row.code)
			}
			if f, u := errors.Is(err, planck.ErrReadForbidden), errors.Is(err, planck.ErrReadUnauthorized); f != row.forbidden || u != row.unauthorized {
				t.Errorf("the error is ErrReadForbidden %t and ErrReadUnauthorized %t; want %t and %t", f, u, row.forbidden, row.unauthorized)
			}
		})
	}

	t.Run("NotFound", func(t *testing.T) {
		srv := &clusterServer{err: status.Error(codes.NotFound, "no such cluster for "+m3b12dAccount)}
		p := loopbackProvider(t, srv, &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}}})
		if got, err := p.ReadCluster(t.Context(), spec); err != nil || got != (planck.ClusterFinding{State: planck.ClusterAbsent}) {
			t.Errorf("ReadCluster = %+v, %v; want it absent", got, err)
		}
	})

	// What planck.ErrReadUnauthorized's comment warns of: a token that was
	// never made reads as one the cloud did not accept, and nothing is sent.
	t.Run("a token source that gives no token", func(t *testing.T) {
		srv := &clusterServer{}
		p := loopbackProvider(t, srv, returnTokens{err: errors.New("no token for " + m3b12dAccount)})
		_, err := p.ReadCluster(t.Context(), spec)
		if !errors.Is(err, planck.ErrReadUnauthorized) || errors.Is(err, planck.ErrReadForbidden) || len(srv.asked) != 0 {
			t.Errorf("ReadCluster = %v after %d reads; want ErrReadUnauthorized and none", err, len(srv.asked))
		}
		noAccount(t, "the error", err.Error())
	})

	t.Run("a cancelled context is no refusal", func(t *testing.T) {
		p := loopbackProvider(t, &clusterServer{}, &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}}})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := p.ReadCluster(ctx, spec)
		if err == nil || errors.Is(err, planck.ErrReadForbidden) || errors.Is(err, planck.ErrReadUnauthorized) ||
			status.Code(err) != codes.Canceled && !errors.Is(err, context.Canceled) {
			t.Errorf("ReadCluster with a cancelled context = %v; want it cancelled", err)
		}
	})
}
