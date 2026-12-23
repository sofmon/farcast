package kube

import (
	"encoding/json"
	"reflect"
	"testing"
)

const aGPUPod = `{"metadata":{"name":"m","labels":{"farcast.sofmon.com/accelerator":"nvidia-l4"}},
 "spec":{"nodeName":"n","nodeSelector":{"cloud.google.com/gke-accelerator":"nvidia-l4","cloud.google.com/gke-spot":"true"},
  "containers":[
   {"name":"a","resources":{"requests":{"cpu":"3500m","memory":"12Gi","ephemeral-storage":"1Gi","nvidia.com/gpu":"1"},
                            "limits":{"nvidia.com/gpu":"1","example.com/nic":"4"}}},
   {"name":"b","resources":{"requests":{"cpu":1},"limits":{"nvidia.com/gpu":2}}}]},
 "status":{"phase":"Running"}}`

// The decoder used to drop everything but cpu and memory, so a GPU Pod looked
// like a small one.
func TestAPodsGPUIsReadAsTheAPIServerWritesIt(t *testing.T) {
	var p Pod
	if err := json.Unmarshal([]byte(aGPUPod), &p); err != nil {
		t.Fatal(err)
	}
	a, ok, err := p.Accelerator()
	if err != nil || !ok {
		t.Fatalf("Accelerator() = %v %v", ok, err)
	}
	// One for the first container, whose request and limit are the same GPU, and
	// two for the second, which gave a limit alone. The network card is not one.
	if want := (Accelerator{Class: "nvidia-l4", Count: 3, Spot: true}); a != want {
		t.Errorf("Accelerator() = %+v, want %+v", a, want)
	}
	if !p.OnMachine() {
		t.Error("a Pod with a node name is on a machine")
	}
	// A bare number is a quantity too.
	if cpu, mem, err := p.Requests(); err != nil || cpu != 4500 || mem != 12*1024 {
		t.Errorf("Requests() = %d %d %v", cpu, mem, err)
	}
	again, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var back Pod
	if err := json.Unmarshal(again, &back); err != nil || !reflect.DeepEqual(p, back) {
		t.Errorf("a Pod does not survive being written and read (%v)", err)
	}
}

func TestAnySignOfAGPUIsEnough(t *testing.T) {
	gpu := func(res string) Pod {
		return Pod{Spec: PodSpec{Containers: []Container{{Resources: ResourceRequirements{
			Requests: ResourceList{Extended: map[string]string{res: "1"}}}}}}}
	}
	for name, c := range map[string]struct {
		pod  Pod
		want bool
	}{
		"another vendor's GPU": {gpu("amd.com/gpu"), true},
		"part of one":          {gpu("nvidia.com/mig-1g.5gb"), true},
		"a TPU":                {gpu("google.com/tpu"), true},
		"something else":       {gpu("example.com/nic"), false},
		"the selector alone":   {Pod{Spec: PodSpec{NodeSelector: map[string]string{AcceleratorSelector: "nvidia-l4"}}}, true},
		"the label alone":      {Pod{Metadata: ObjectMeta{Labels: map[string]string{AcceleratorLabel: "nvidia-l4"}}}, true},
		"nothing":              {Pod{}, false},
	} {
		a, ok, err := c.pod.Accelerator()
		if err != nil || ok != c.want {
			t.Errorf("%s: %v %v, want %v", name, ok, err, c.want)
		}
		if a.Class != "" {
			t.Errorf("%s: class %q; one statement without the other names no class", name, a.Class)
		}
	}
	if _, _, err := (Pod{Spec: PodSpec{InitContainers: []Container{{Resources: ResourceRequirements{
		Limits: ResourceList{Extended: map[string]string{"nvidia.com/gpu": "one"}}}}}}}).Accelerator(); err == nil {
		t.Error("a GPU count that is not a number was read as none")
	}
}
