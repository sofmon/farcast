package kube

import (
	"encoding/json"
	"strings"
	"time"
)

// Only the fields TechnoCore reads are declared. This is the deliberate half
// of not vendoring client-go: a typed client models the whole API, and the
// whole API is not what a kernel that lists pods and patches a scale
// subresource needs. Unknown fields are ignored by encoding/json, so a server
// newer than this struct is a non-event.

type ObjectMeta struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	UID       string `json:"uid"`
	// ResourceVersion drives optimistic concurrency on writes. It is read
	// so that a second writer gets a conflict rather than silently winning —
	// TechnoCore runs one replica, and this is what makes a second one loud.
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	Labels            map[string]string `json:"labels"`
	Annotations       map[string]string `json:"annotations"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	// DeletionTimestamp is set once a delete is in flight. A terminating pod
	// still bills, and still appears in a list, so it is read rather than
	// assumed absent.
	DeletionTimestamp *time.Time `json:"deletionTimestamp"`
}

// ResourceList is a container's requests or limits.
//
// Extended holds every other resource whose name has a "/" in it, which is how
// Kubernetes names what a device plugin offers: "nvidia.com/gpu". They are
// kept by name rather than by a field for each, so that a GPU from another
// vendor is seen as a GPU this build cannot price and not as nothing.
type ResourceList struct {
	CPU      string
	Memory   string
	Extended map[string]string
}

// UnmarshalJSON reads cpu, memory and the extended resources, and drops the
// rest (ephemeral-storage, hugepages).
func (r *ResourceList) UnmarshalJSON(b []byte) error {
	var all map[string]quantity
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	*r = ResourceList{CPU: string(all["cpu"]), Memory: string(all["memory"])}
	for k, v := range all {
		if strings.Contains(k, "/") {
			if r.Extended == nil {
				r.Extended = map[string]string{}
			}
			r.Extended[k] = string(v)
		}
	}
	return nil
}

// MarshalJSON writes what UnmarshalJSON reads.
func (r ResourceList) MarshalJSON() ([]byte, error) {
	all := make(map[string]string, len(r.Extended)+2)
	for k, v := range r.Extended {
		all[k] = v
	}
	all["cpu"], all["memory"] = r.CPU, r.Memory
	return json.Marshal(all)
}

// quantity is a resource quantity on the wire. The API server writes a string;
// a manifest may hold a bare number, which means the same.
type quantity string

func (q *quantity) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*q = quantity(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*q = quantity(n)
	return nil
}

type ResourceRequirements struct {
	Requests ResourceList `json:"requests"`
	// Limits are read for the extended resources alone: a GPU may be asked
	// for as a limit with no request, and the API server then sets the
	// request to it. CPU and memory limits are not billed.
	Limits ResourceList `json:"limits"`
}

type Container struct {
	Name      string               `json:"name"`
	Resources ResourceRequirements `json:"resources"`
}

type PodSpec struct {
	Containers []Container `json:"containers"`
	// InitContainers are declared because Autopilot bills the maximum of the
	// init and main container request sets, not their sum. Ignoring them
	// would under-report a pod whose init step is the expensive one.
	InitContainers []Container `json:"initContainers"`
	NodeName       string      `json:"nodeName"`
	// NodeSelector is how a Pod asks Autopilot for a GPU and for Spot
	// capacity, and so what the cloud bills on.
	NodeSelector map[string]string `json:"nodeSelector"`
}

type PodCondition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type PodStatus struct {
	Phase      string         `json:"phase"`
	Conditions []PodCondition `json:"conditions"`
	StartTime  *time.Time     `json:"startTime"`
}

type Pod struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
	Status   PodStatus  `json:"status"`
}

// Pod phases that matter here. A pod is billable from the moment Autopilot
// reserves capacity for it, which is before it Runs — so Pending counts.
const (
	PodPending   = "Pending"
	PodRunning   = "Running"
	PodSucceeded = "Succeeded"
	PodFailed    = "Failed"
)

// Billable reports whether Autopilot is charging for this pod.
//
// Pending is included deliberately: a pod stuck pulling a large image has had
// capacity reserved and is being billed, and a meter that ignored it would
// under-report exactly the workload most likely to be misbehaving. Succeeded
// and Failed pods hold no capacity and are excluded even though they are still
// listed.
func (p Pod) Billable() bool {
	switch p.Status.Phase {
	case PodPending, PodRunning:
		return true
	default:
		return false
	}
}

// Ready reports whether the pod's Ready condition is true.
func (p Pod) Ready() bool {
	for _, c := range p.Status.Conditions {
		if c.Type == "Ready" {
			return c.Status == "True"
		}
	}
	return false
}

// Requests returns what Autopilot bills this pod for: per-container requests
// summed across the main containers, floored by the largest single init
// container, which is the shape of Autopilot's own calculation.
func (p Pod) Requests() (cpuMilli, memMiB int, err error) {
	for _, c := range p.Spec.Containers {
		cpu, mem, err := containerRequests(c)
		if err != nil {
			return 0, 0, err
		}
		cpuMilli += cpu
		memMiB += mem
	}
	for _, c := range p.Spec.InitContainers {
		cpu, mem, err := containerRequests(c)
		if err != nil {
			return 0, 0, err
		}
		cpuMilli = max(cpuMilli, cpu)
		memMiB = max(memMiB, mem)
	}
	return cpuMilli, memMiB, nil
}

func containerRequests(c Container) (int, int, error) {
	var cpu, mem int
	var err error
	if s := c.Resources.Requests.CPU; s != "" {
		if cpu, err = ParseCPUMilli(s); err != nil {
			return 0, 0, err
		}
	}
	if s := c.Resources.Requests.Memory; s != "" {
		if mem, err = ParseMemMiB(s); err != nil {
			return 0, 0, err
		}
	}
	return cpu, mem, nil
}

// The labels a Pod's GPU is read from. The first two are Google's, in the
// Pod's node selector, and are what Autopilot places and bills by. The last is
// FarCast's own statement of the same class, on the Pod.
const (
	AcceleratorSelector = "cloud.google.com/gke-accelerator"
	SpotSelector        = "cloud.google.com/gke-spot"
	AcceleratorLabel    = "farcast.sofmon.com/accelerator"
)

// Accelerator is the GPU a Pod asks for.
type Accelerator struct {
	// Class is the GPU's name in the node selector. It is empty when the Pod
	// names none, or when FarCast's own label says something else: a Pod whose
	// two statements differ is not one this build can price.
	Class string
	Count int
	Spot  bool
}

// Accelerator reports the GPU a Pod asks for, and false when it asks for none.
//
// Any one sign is enough: the node selector, the label, or a GPU among the
// resources. Missing one would price a GPU machine as a small Pod.
func (p Pod) Accelerator() (Accelerator, bool, error) {
	var main, first int
	for _, c := range p.Spec.Containers {
		n, err := containerGPUs(c)
		if err != nil {
			return Accelerator{}, false, err
		}
		main += n
	}
	for _, c := range p.Spec.InitContainers {
		n, err := containerGPUs(c)
		if err != nil {
			return Accelerator{}, false, err
		}
		first = max(first, n)
	}
	a := Accelerator{
		Class: p.Spec.NodeSelector[AcceleratorSelector],
		Count: max(main, first),
		Spot:  p.Spec.NodeSelector[SpotSelector] == "true",
	}
	label := p.Metadata.Labels[AcceleratorLabel]
	if a.Class == "" && label == "" && a.Count == 0 {
		return Accelerator{}, false, nil
	}
	if a.Class != label {
		a.Class = ""
	}
	return a, true, nil
}

// containerGPUs counts the GPUs a container is given: the larger of what it
// requests and its limit, for each resource that is a GPU or a TPU.
func containerGPUs(c Container) (int, error) {
	var n int
	for name, request := range c.Resources.Requests.Extended {
		if !isAccelerator(name) {
			continue
		}
		got, err := larger(request, c.Resources.Limits.Extended[name])
		if err != nil {
			return 0, err
		}
		n += got
	}
	for name, limit := range c.Resources.Limits.Extended {
		if _, both := c.Resources.Requests.Extended[name]; both || !isAccelerator(name) {
			continue
		}
		got, err := larger(limit, "")
		if err != nil {
			return 0, err
		}
		n += got
	}
	return n, nil
}

// isAccelerator knows a GPU by its resource's name: any vendor's "gpu", a
// "tpu", and everything of NVIDIA's, whose shares of a GPU have names of their
// own ("nvidia.com/mig-1g.5gb").
func isAccelerator(resource string) bool {
	vendor, name, _ := strings.Cut(resource, "/")
	return name == "gpu" || name == "tpu" || vendor == "nvidia.com"
}

func larger(quantities ...string) (int, error) {
	var most int
	for _, q := range quantities {
		if q == "" {
			continue
		}
		v, err := ParseQuantity(q)
		if err != nil {
			return 0, err
		}
		n, err := ceilInt(v)
		if err != nil {
			return 0, err
		}
		most = max(most, n)
	}
	return most, nil
}

// OnMachine reports whether the Pod has been given a machine. A GPU Pod that
// waits for one, for want of quota or of a GPU in the zone, is not billed.
func (p Pod) OnMachine() bool { return p.Spec.NodeName != "" }

type PodList struct {
	Items []Pod `json:"items"`
}

type DeploymentSpec struct {
	Replicas *int           `json:"replicas"`
	Selector *LabelSelector `json:"selector"`
	// Template is read only so a resize can see what the cluster STORED.
	// GKE Autopilot rewrites a request below its floor in the pod template
	// itself, so a patch can be accepted and the workload still not carry
	// what was asked for.
	Template PodTemplateSpec `json:"template"`
}

// PodTemplateSpec is the pod a workload creates.
type PodTemplateSpec struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
}

type DeploymentStatus struct {
	Replicas          int `json:"replicas"`
	ReadyReplicas     int `json:"readyReplicas"`
	AvailableReplicas int `json:"availableReplicas"`
}

type Deployment struct {
	Metadata ObjectMeta       `json:"metadata"`
	Spec     DeploymentSpec   `json:"spec"`
	Status   DeploymentStatus `json:"status"`
}

type DeploymentList struct {
	Items []Deployment `json:"items"`
}

// Status is the API server's error object. It is returned with a 4xx/5xx and
// carries more than the HTTP code does — the reason is what distinguishes a
// missing object from a forbidden one when both could be a 404.
type Status struct {
	Kind    string `json:"kind"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
	Code    int    `json:"code"`
}

// LabelSelector is a Deployment's claim on pods.
type LabelSelector struct {
	MatchLabels map[string]string `json:"matchLabels"`
}

// Matches reports whether a pod's labels satisfy the selector.
//
// A nil or empty selector matches NOTHING, which is the opposite of the
// Kubernetes API's own convention for an empty selector in some contexts. The
// reason is the use this package puts it to: attributing pods to the workload
// a cost shutdown would scale. An empty selector that matched everything would
// attribute every pod in the namespace to one deployment, and the shutdown
// would stop a workload believing it was stopping far more than it was.
func (s *LabelSelector) Matches(labels map[string]string) bool {
	if s == nil || len(s.MatchLabels) == 0 {
		return false
	}
	for k, v := range s.MatchLabels {
		if labels[k] != v {
			return false
		}
	}
	return true
}

// ServiceTypeLoadBalancer is the Service type that bills a load balancer.
const ServiceTypeLoadBalancer = "LoadBalancer"

// ServiceSpec is the one part of a Service TechnoCore reads: its type.
type ServiceSpec struct {
	Type string `json:"type"`
}

// Service is read for exactly one reason: whether FatLine's tunnel is fronted
// by a billed load balancer (ADR 0005), which is instance overhead the kernel
// meters (ADR 0009 decision 4).
type Service struct {
	Metadata ObjectMeta  `json:"metadata"`
	Spec     ServiceSpec `json:"spec"`
}

// ConfigMap is where the cost ledger is checkpointed. It is the one piece of
// cloud-resident state TechnoCore keeps, and it discloses nothing: the
// provider computed every number in it before TechnoCore did.
type ConfigMap struct {
	Kind       string            `json:"kind,omitempty"`
	APIVersion string            `json:"apiVersion,omitempty"`
	Metadata   ObjectMeta        `json:"metadata"`
	Data       map[string]string `json:"data"`
}
