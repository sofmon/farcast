// Package cluster is FarCast's operations on an instance's cluster: apply a
// manifest stream, await a rollout, read a Service's external IP, read the
// kernel's checkpoint and an application Deployment's state, create or
// compare-and-replace the keyholder's key pin, create what is missing, and (ADR
// 0023 M2.8) read one object's metadata and delete a Secret. Every Client is
// built by Open, as one of the instance's two identities, and works
// in-process through internal/kube: the reader for the read commands, for
// reader grant's check, and for a plan's reads under --plan and --confirm;
// the writer for a writing command's other reads, an interactive or --yes
// run's plan among them, and every write. Every write is a server-side apply
// as farcast, except the pin's create and replace, the creates of what is
// missing, and the uid-preconditioned delete of a Secret (git-credential rm and
// publish), which takes no field manager. It starts no program: kubectl, its
// allowlisted environment and the Runner seam went in ADR 0023 M2.7.
package cluster

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
)

// Client applies workloads to a cluster and reads them back, in-process as
// the instance's reader or writer (Open).
type Client struct {
	// kube is the in-process client Open built, as the instance's reader or
	// writer. It is never nil: every Client is built by Open.
	kube *kube.Client
	// warnings receives the kube client's Warning texts and Logs' notes
	// (Open); warned is how many Warning texts have been written. Both are
	// written under warnMu.
	warnings io.Writer
	warnMu   sync.Mutex
	warned   int

	// poll is the wait between the reads of RolloutStatus, WaitExternalIP and
	// WaitJob; zero is each one's own (2 s, 3 s and 5 s). cluster's tests set
	// it so that several reads take no time.
	poll time.Duration
}

// Apply applies a rendered multi-document stream in-process (ADR 0023 M2.7,
// design §5.3): the stream is split and checked by kube.SplitStream, and each
// document is sent as its own forced server-side apply (kube.Client.Apply,
// force=true, as fieldManager farcast), in stream order, the warnings each
// answer carried written after it. Re-applying an unchanged document is
// meant to change nothing: on an envtest kube-apiserver 1.36.2 on
// 2026-11-19, every stream rendered on M2.7b's tree, before its commit,
// applied twice with nothing moved (docs/runbooks/adr-0023-m2-realapi.md,
// Run 2). Under Autopilot the kernel's and FatLine's Deployments did too (M2's walk).
//
// A reader client refuses it before anything is sent, and so does a stream
// SplitStream refuses or one that holds no document. Apply stops at the first
// document that fails, and its error says how many documents before it were
// applied and names the one that failed; nothing after it is sent. No apply
// is atomic: the documents before the failure stay applied.
func (c *Client) Apply(ctx context.Context, manifests []byte) error {
	if err := c.neverWrites(); err != nil {
		return err
	}
	docs, err := kube.SplitStream(manifests)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return fmt.Errorf("cluster: the stream holds no document, so nothing was sent: %w", kube.ErrRefusedDocument)
	}
	return c.applyDocuments(ctx, docs)
}

// ApplyAt applies a manifest of exactly one document, as Apply applies each
// of a stream's, and lets that document carry metadata.resourceVersion when
// resourceVersion is not "" (kube.AllowResourceVersion; ADR 0023 M2.7,
// design A30-40 as §31's A31-2 amends it). The API server holds the apply to
// it: one that is no longer the stored object's is a 409 that unwraps to
// tkube.ErrConflict, and nothing is written. An object deleted since it was
// read is created again, which no resourceVersion can tell from one never
// there. With resourceVersion "" it is Apply of one document, with no
// precondition.
//
// A reader client refuses it before anything is sent, and so does a manifest
// SplitStream refuses, or one that holds no document or more than one.
func (c *Client) ApplyAt(ctx context.Context, manifest []byte, resourceVersion string) error {
	if err := c.neverWrites(); err != nil {
		return err
	}
	docs, err := kube.SplitStream(manifest, kube.AllowResourceVersion(resourceVersion))
	if err != nil {
		return err
	}
	if len(docs) != 1 {
		return fmt.Errorf("cluster: ApplyAt applies exactly one document, and the manifest holds %d, so nothing was sent: %w", len(docs), kube.ErrRefusedDocument)
	}
	return c.applyDocuments(ctx, docs)
}

// CreateMissing makes the one Secret or ConfigMap that manifest describes,
// unless one of its name is there, which stays as it is (kube.Client.
// CreateMissing). made says whether this call made it. A reader client refuses
// it before anything is sent, and so does a manifest that does not hold exactly
// one document.
func (c *Client) CreateMissing(ctx context.Context, manifest []byte) (made bool, err error) {
	if err := c.neverWrites(); err != nil {
		return false, err
	}
	docs, err := kube.SplitStream(manifest)
	if err != nil {
		return false, err
	}
	if len(docs) != 1 {
		return false, fmt.Errorf("cluster: CreateMissing makes exactly one object, and the manifest holds %d, so nothing was sent: %w", len(docs), kube.ErrRefusedDocument)
	}
	made, err = c.kube.CreateMissing(ctx, docs[0])
	c.flushWarnings()
	return made, err
}

// applyDocuments sends each of docs as its own forced server-side apply, in
// order, writing the warnings each answer carried after it, and stops at the
// first that fails (Apply's rules). The answer's metadata is not read.
func (c *Client) applyDocuments(ctx context.Context, docs []kube.Document) error {
	for i, d := range docs {
		_, err := c.kube.Apply(ctx, d, true)
		c.flushWarnings()
		if err != nil {
			return fmt.Errorf("cluster: %d of %d documents were applied before %s failed: %w", i, len(docs), traceName(d), err)
		}
	}
	return nil
}

// traceName names a document as Apply's error names it: "<Kind>
// <namespace>/<name>", or "<Kind> <name>" for a cluster-scoped one. It is
// built from the Document, whose kind, namespace and name SplitStream
// checked, never from the server's answer.
func traceName(d kube.Document) string {
	if d.Namespace == "" {
		return d.Kind.Kind + " " + d.Name
	}
	return d.Kind.Kind + " " + d.Namespace + "/" + d.Name
}

// RolloutStatus blocks until the named Deployment is rolled out or the timeout
// elapses. It judges the Deployment itself, read every 2 s, by
// kube.RolloutState.
func (c *Client) RolloutStatus(ctx context.Context, namespace, name string, timeout time.Duration) error {
	return c.rolloutInProcess(ctx, namespace, name, timeout)
}

// StatefulSetSettled reports, from one read, whether the named StatefulSet has
// replaced every replica that its last change replaces.
func (c *Client) StatefulSetSettled(ctx context.Context, namespace, name string) (bool, error) {
	s, err := c.kube.GetStatefulSet(ctx, namespace, name)
	c.flushWarnings()
	if err != nil {
		return false, err
	}
	return s.Status.ObservedGeneration >= s.Metadata.Generation && s.Status.CurrentRevision == s.Status.UpdateRevision, nil
}

// WaitExternalIP reads the named Service every 3 s until its load-balancer
// ingress IP is assigned or the timeout elapses.
func (c *Client) WaitExternalIP(ctx context.Context, namespace, name string, timeout time.Duration) (string, error) {
	return c.externalIPInProcess(ctx, namespace, name, timeout)
}

// JobResult is how a build Job ended.
type JobResult struct {
	Succeeded bool
	// Message is the container's termination message, which is where the
	// build reports the digest it pushed. Kubernetes surfaces it in the Pod's
	// status, so reading it needs no log parsing and no shared volume.
	Message string
	// UID is the Job's metadata.uid, as the GET that ended WaitJob's wait, or
	// JobState's one GET, read it: which Job this result is of, since a Job's
	// name is deterministic and a Job of the same name may be another one.
	UID string
}

// WaitJob blocks until a Job succeeds or fails, reading it every 5 s.
//
// It watches for both, rather than for completion alone as `kubectl wait
// --for=condition=complete` would: a build that fails would sit there until
// the timeout and be reported as a timeout, which is the wrong diagnosis for a
// Containerfile that does not compile.
func (c *Client) WaitJob(ctx context.Context, namespace, name string, timeout time.Duration) (JobResult, error) {
	return c.waitJobInProcess(ctx, namespace, name, timeout)
}

// JobState reads a Job once, and reports whether it is there: its uid, and
// whether it has succeeded as WaitJob judges it. It reads no pod, so Message
// is always "", and a Job that has not succeeded may be running or may have
// failed: a caller uses JobState for a Job's presence and uid, and WaitJob for
// its outcome.
//
// The Job is absent only when the API server says so: a 404 whose body is a
// Kubernetes Status. A 403, or a 404 from anything else, is an error with
// found false, and never absent.
func (c *Client) JobState(ctx context.Context, namespace, name string) (JobResult, bool, error) {
	return c.jobStateInProcess(ctx, namespace, name)
}

// JobLogs returns a Job's output: a build failure the operator has to read, or
// a manifest read whose whole point is what it printed.
//
// A non-positive lines asks for everything. That is not a convenience — a
// fetch's stdout IS the manifest, and a tail of it is a manifest that parses
// and is missing its first applications.
func (c *Client) JobLogs(ctx context.Context, namespace, job string, lines int) (string, error) {
	return c.jobLogsInProcess(ctx, namespace, job, lines)
}

// Workload is one Deployment or StatefulSet, as much of it as a listing needs.
type Workload struct {
	// Kind is "Deployment" or "StatefulSet". It is carried because reading a
	// workload's logs needs the kind in the target, and guessing "deployment/"
	// is how the Phase 4.3 walk found the key holder invisible to `farcast ps`.
	Kind      string
	Namespace string
	Name      string
	Desired   int
	Ready     int
	Images    []string
	// Containers is the Pod template's containers, in the Pod's order, each
	// with what it requests: what a Pod costs is the sum of them, and a
	// published application has two (ADR 0026 decision 5).
	Containers []WorkloadContainer
	Labels     map[string]string
	CreatedAt  time.Time
}

// WorkloadContainer is one container of a listed workload's Pod template.
type WorkloadContainer struct {
	Name  string
	Image string
	// Requests is what the container requests; one that is not set is 0, and
	// so is one that is set and does not parse.
	Requests Requests
	// Unreadable is true when a request is set and does not parse. A listing
	// goes on without it, because one bad quantity must not hide a whole
	// namespace, and says so here, because the 0 in its place would read as a
	// container that reserves nothing.
	Unreadable bool
}

// Workloads lists the Deployments and StatefulSets in a namespace.
//
// Both kinds, because FarCast runs both: the key holder is a StatefulSet, and
// a listing that asked only for Deployments showed an instance with no storage
// in it at all. The Phase 4.3 walk found that — `farcast ps --all` claimed to
// show FarCast's own components and silently omitted one of them.
//
// It lists each kind on its own, paged, and stamps the kind from the list it
// came from.
func (c *Client) Workloads(ctx context.Context, namespace string) ([]Workload, error) {
	return c.workloadsInProcess(ctx, namespace)
}

// DeploymentState is what run's review and plan need of one live application
// Deployment (ADR 0023 §5.4 and A23-46): whether it is there, the replicas
// and requests it runs with, and whether the kernel resized it after farcast
// last applied it. The zero value is an absent Deployment.
type DeploymentState struct {
	Present bool
	// Replicas is spec.replicas, nil when the answer carried none.
	Replicas *int32
	// Requests is each container's requests, by container name; a request
	// that is not set is 0. It is nil only when the Deployment is absent.
	Requests map[string]Requests
	// Images is each container's image, by container name. It is nil only
	// when the Deployment is absent.
	Images map[string]string
	// InitContainers are the names of the containers that Kubernetes starts
	// before those. farcast writes none.
	InitContainers []string
	// PartOf is the Deployment's app.kubernetes.io/part-of label: the
	// deployment, one manifest's applications, that this one belongs to.
	PartOf string
	// Origin says which repository, instance and namespace its Pods came
	// from: the label routes.OriginLabel of the Pod template, "" for one that
	// an earlier farcast deployed (ADR 0026 decision 3).
	Origin string
	// Replaced is the number that the app's door in the Pod template was
	// rendered with (translate.ReplacedAnnotation), as the text it is, "" when
	// there is none.
	Replaced string
	// AdaptedAt is the kernel's stamp on the Deployment, the
	// farcast.sofmon.com/adapted-at annotation (kernel.AdaptedAtLabel), as
	// the kernel itself reads it (kernel.Target.AdaptedAt), in UTC. It is
	// zero when the annotation is absent or does not parse: never adapted.
	AdaptedAt time.Time
	// LastAppliedAt is the newest time among the Deployment's own
	// managed-fields entries that record an apply by farcast
	// (kube.IsOwnApply: farcast's own Apply of the object), in UTC, zero
	// when there is none. Another manager's write, kubectl's apply and the
	// kernel's scale and resize writes among them, never moves it. Kubernetes moves an entry's time only when that
	// manager changes a value, so an apply that changed nothing leaves it
	// where it was.
	LastAppliedAt time.Time
	// ResourceVersion is metadata.resourceVersion.
	ResourceVersion string
}

// HasDoor reports whether the Deployment carries the app's door (ADR 0026
// decision 5): a container named doorContainer in its Pod template. An absent
// Deployment has none.
func (s DeploymentState) HasDoor() bool {
	_, ok := s.Images[doorContainer]
	return ok
}

// Requests is one container's requests: milli-CPU and MiB, each rounded up as
// tkube parses a quantity.
type Requests struct{ CPUMilli, MemMiB int64 }

// DeploymentState reads one Deployment, once, as run's review, its plan and
// its re-read need it.
//
// The Deployment is absent only when the API server says so: a 404 whose
// body is a Kubernetes Status, which is Present false and no error. A 403, or
// a 404 from anything else, is an error and never absent: an application
// read as absent would read as one this deploy creates, never as one it
// restarts. A set request that does not parse is an error wrapping
// kube.ErrUnreadable.
func (c *Client) DeploymentState(ctx context.Context, namespace, name string) (DeploymentState, error) {
	return c.deploymentStateInProcess(ctx, namespace, name)
}

// NotReady is what keeps the newest Pod of a published application from getting
// ready (ADR 0026 decision 1).
type NotReady struct {
	// Container is the one that is not ready, "" when it is the Pod itself.
	Container string
	// Reason is Kubernetes' own word for it, from the closed list
	// notReadyReasons, "other" for a word that is not in it, and "" when it
	// gives none. Last is the same for the run before the last restart.
	Reason, Last string
	// DoorAlone says that everything runs, and that only the app's door is not
	// ready. The door is ready when it can reach the application, so then the
	// application does not answer where it has to.
	DoorAlone bool
	// AppLast is then why the application's last run ended, "" when it never
	// did. One that ends again and again runs in between, and would otherwise
	// look like one that answers elsewhere.
	AppLast string
}

// WhyNotReady reads the Pods of an application that has the app's door, or of one
// of the public parts, and says what keeps the newest one from getting ready.
// found is false when there is no such Pod.
func (c *Client) WhyNotReady(ctx context.Context, namespace, application string) (why NotReady, found bool, err error) {
	return c.whyNotReadyInProcess(ctx, namespace, application)
}

// PodVersion is which Pod it is, and what it was made from.
type PodVersion struct {
	UID string
	// Images is each container's image, by container name.
	Images map[string]string
	// Replaced is [DeploymentState.Replaced] of the Pod's own template.
	Replaced string
}

// ReadyPod reads what the newest Pod of a Deployment that is ready was made from.
// After a rollout that did not end, that is not what the Deployment says. found
// is false when no Pod is ready.
func (c *Client) ReadyPod(ctx context.Context, namespace, deployment string) (v PodVersion, found bool, err error) {
	return c.readyPodInProcess(ctx, namespace, deployment)
}

// NewestPod reads when the newest Pod of a Deployment was made. A container that
// starts again and again stays in its Pod and does not change that. found is
// false when there is no Pod.
func (c *Client) NewestPod(ctx context.Context, namespace, deployment string) (made time.Time, found bool, err error) {
	p, found, err := c.newestPod(ctx, namespace, map[string]string{"app.kubernetes.io/name": deployment}, nil)
	return p.Metadata.CreationTimestamp, found, err
}

// ContainerArgs reads one Deployment, once, and returns the arguments of the
// container named container in its Pod template, none when it has no such
// container, and whether the Deployment is there. kernel deploy reads which
// cost limit TechnoCore was given with it (ADR 0026 decision 10).
//
// The Deployment is absent only when the API server says so, as
// DeploymentState tells it: a refused read is an error, and never an instance
// with no kernel.
func (c *Client) ContainerArgs(ctx context.Context, namespace, deployment, container string) (args []string, found bool, err error) {
	return c.containerArgsInProcess(ctx, namespace, deployment, container)
}

// ConfigMapValue returns one key from a ConfigMap, and reports whether the
// ConfigMap exists at all.
//
// The key is looked up as it is in the ConfigMap's decoded data. The keys
// FarCast stores contain dots, and a jsonpath read, as kubectl's was, takes a
// dot for a path separator: `{.data.checkpoint.json}` asks for something that
// does not exist and returns empty rather than failing, and empty reads as
// "the kernel has never checkpointed".
//
// The ConfigMap is absent only when the API server says so: a 404 whose body
// is a Kubernetes Status. A 403, or a 404 from anything else, is an error and
// never absent.
func (c *Client) ConfigMapValue(ctx context.Context, namespace, name, key string) (string, bool, error) {
	return c.configMapValueInProcess(ctx, namespace, name, key)
}

// ConfigMapData returns a ConfigMap's data and its resourceVersion, and
// reports whether it exists. The resourceVersion is what ReplaceConfigMap
// compares against: a write only over what was read.
func (c *Client) ConfigMapData(ctx context.Context, namespace, name string) (map[string]string, string, bool, error) {
	return c.configMapDataInProcess(ctx, namespace, name)
}

// CreateConfigMap creates a ConfigMap and fails if it already exists. Unlike
// Apply it never overwrites: the caller read "absent" and writes only over
// that. A reader client refuses it before anything is sent. A writer creates
// it in-process (kube.Client.CreateConfigMap, a POST of manifest as it is,
// never an apply), and an AlreadyExists unwraps to tkube.ErrConflict.
func (c *Client) CreateConfigMap(ctx context.Context, manifest []byte) error {
	if err := c.neverWrites(); err != nil {
		return err
	}
	err := c.kube.CreateConfigMap(ctx, manifest)
	c.flushWarnings()
	return err
}

// CreateMissingConfigMap creates a ConfigMap unless one of its name is there,
// which stays as it is and is no error: made is then false. A reader client
// refuses it before anything is sent (kube.Client.CreateMissingConfigMap).
func (c *Client) CreateMissingConfigMap(ctx context.Context, manifest []byte) (made bool, err error) {
	if err := c.neverWrites(); err != nil {
		return false, err
	}
	made, err = c.kube.CreateMissingConfigMap(ctx, manifest)
	c.flushWarnings()
	return made, err
}

// ReplaceConfigMap replaces a ConfigMap whose manifest names the
// resourceVersion it was read at; the API server refuses it with a conflict
// if anything has written since. A reader client refuses it before anything
// is sent. A writer replaces it in-process (kube.Client.ReplaceConfigMap, a
// PUT of manifest as it is): a conflict unwraps to tkube.ErrConflict, and a
// manifest that names no resourceVersion is kube.ErrRefusedDocument, with
// nothing sent.
func (c *Client) ReplaceConfigMap(ctx context.Context, manifest []byte) error {
	if err := c.neverWrites(); err != nil {
		return err
	}
	err := c.kube.ReplaceConfigMap(ctx, manifest)
	c.flushWarnings()
	return err
}

// Namespaces lists every namespace in the cluster, paged, the names sorted.
//
// The whole list rather than a membership test per name: callers use it to
// refuse before doing expensive work, and an operator who mistyped two names
// should be told about both in one go.
func (c *Client) Namespaces(ctx context.Context) ([]string, error) {
	return c.namespacesInProcess(ctx, "")
}

// NamespacesLabelled lists the namespaces that carry a label selector, by name,
// sorted, in-process and paged.
func (c *Client) NamespacesLabelled(ctx context.Context, selector string) ([]string, error) {
	return c.namespacesInProcess(ctx, selector)
}

// Logs writes a workload's logs to out, optionally following them. target is
// deployment/<name> or statefulset/<name>, and lines is the tail of each
// container's log, a negative lines all of it.
//
// It reads the pod kubectl logs would choose (kube.PickPod, by the
// workload's own selector), and every container of it but the app's door:
// init, then main, then ephemeral. A published application's Pod carries the
// door beside the application (ADR 0026 decision 5), and the door's lines are
// not the application's. With door it reads the door alone, in the pod
// PickPod chooses among those that carry one, and a workload none of whose
// pods does is refused with an error wrapping ErrNoDoor, no log read. No
// other workload has a container of the door's name, so for every other one
// nothing is left out.
//
// Without follow the containers are read one after another; with follow at
// once, at most five, each written to out a whole line at a time, and a
// cancelled ctx is the operator ending the follow, not a failure. With
// previous, a container that has no previous instance is a note on the
// warnings writer, never on out, which carries the containers' own bytes.
func (c *Client) Logs(ctx context.Context, out io.Writer, namespace, target string, lines int, follow, previous, door bool) error {
	return c.logsInProcess(ctx, out, namespace, target, lines, follow, previous, door)
}
