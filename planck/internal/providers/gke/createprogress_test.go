package gke

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/sofmon/farcast/planck"
)

// TestCreateClusterTellsItsProgress: the create once the cloud took it, then
// each read that finds the cluster not ready; nothing for a cluster found
// ready, a create the cloud refused, or the read that ends the wait. The
// same create without the hook asks the cloud the same and returns the same.
func TestCreateClusterTellsItsProgress(t *testing.T) {
	absent := stateResult{exists: false}
	starting := stateResult{state: clusterState{RawStatus: "PROVISIONING"}, exists: true}
	running := stateResult{state: clusterState{RawStatus: "RUNNING", Endpoint: "uid.us-central1.gke.goog", SystemLogsOnly: true,
		NodeServiceAccount: testNodeAccount}, exists: true}
	failed := stateResult{state: clusterState{RawStatus: "ERROR"}, exists: true}
	asked := planck.CreateProgress{Step: planck.CreateAsked}
	waited := func(polls int) planck.CreateProgress {
		return planck.CreateProgress{Step: planck.CreateWaiting, Polls: polls, RetryIn: time.Millisecond}
	}
	refused := errors.New("refused")
	for _, row := range []struct {
		name      string
		states    []stateResult
		createErr error
		want      []planck.CreateProgress
	}{
		{"made", []stateResult{absent, starting, starting, running}, nil, []planck.CreateProgress{asked, waited(1), waited(2)}},
		{"found ready", []stateResult{running}, nil, nil},
		{"found and not ready", []stateResult{starting, starting, running}, nil, []planck.CreateProgress{waited(1)}},
		{"the create refused", []stateResult{absent}, refused, nil},
		{"failed on the way", []stateResult{absent, starting, failed}, nil, []planck.CreateProgress{asked, waited(1)}},
	} {
		t.Run(row.name, func(t *testing.T) {
			create := func(progress func(planck.CreateProgress)) (*planck.Cluster, string, *fakeClient) {
				api := &fakeClient{states: row.states, createErr: row.createErr}
				c, err := newTestProvider(api).CreateCluster(context.Background(),
					planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount, Progress: progress})
				said := ""
				if err != nil {
					said = err.Error()
				}
				return c, said, api
			}
			var got []planck.CreateProgress
			c, said, api := create(func(p planck.CreateProgress) { got = append(got, p) })
			if !reflect.DeepEqual(got, row.want) {
				t.Errorf("told %+v, want %+v", got, row.want)
			}
			plain, plainSaid, plainAPI := create(nil)
			if !reflect.DeepEqual(c, plain) || said != plainSaid {
				t.Errorf("with the hook: %v, %q; without it: %v, %q", c, said, plain, plainSaid)
			}
			if api.getCalls != plainAPI.getCalls || !reflect.DeepEqual(api.created, plainAPI.created) {
				t.Errorf("the hook changed what the cloud was asked: %d reads and %+v, not %d and %+v",
					api.getCalls, api.created, plainAPI.getCalls, plainAPI.created)
			}
		})
	}
}

// TestReadClusterTellsNoProgress: a plan's read of the same spec is no
// create, and tells nothing.
func TestReadClusterTellsNoProgress(t *testing.T) {
	api := &fakeClient{states: []stateResult{{state: clusterState{RawStatus: "PROVISIONING"}, exists: true}}}
	spec := planck.ClusterSpec{Name: "demo", NodeServiceAccount: testNodeAccount,
		Progress: func(p planck.CreateProgress) { t.Errorf("told %+v", p) }}
	if _, err := newTestProvider(api).ReadCluster(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
}
