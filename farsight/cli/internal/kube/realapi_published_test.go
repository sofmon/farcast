//go:build realapi

// The five tests ADR 0026 P1 asks a real API server, and a sixth on the closed
// policy. They are part of the suite realapi_test.go describes: its variables,
// its rules and its helpers, and no run but by the runbook
// docs/runbooks/adr-0026-p1-realapi.md. ./check.sh type-checks and lints this
// file, and never runs it.
//
// They rest on what Planck renders, not on documents of their own: they read
// the files that planck/translate's TestGoldenPublished pins to the byte,
// because this package may import nothing of FarCast's but its few (doc_test.go).
// What they ask is whether those exact documents survive farcast's forced
// applies. If one of the first four fails, P3 does not start and ADR 0026's
// decision 5 is opened again. If the fifth fails, `publish rm` and `redeploy`
// need another way to leave an application stopped.
//
// envtest has no controllers and no kubelet: no Pod starts, no Service gets an
// address, and nothing here shows that a door answers. That is P4's walk.
package kube

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// What Planck's files name. The images in them are never pulled.
const (
	publishedApp      = "web"
	doorContainer     = "farcast-door"
	doorPortName      = "farcast-door"
	entrancePolicy    = "farcast-door-web"
	certificateSecret = "farcast-certificate-web"
	// renewerManager is the field manager the certificate renewer will write as.
	renewerManager = "concourse-renewer"
)

// The files: a published application's Deployment and Service, the same with
// its number of copies left out, and both without the app's door.
const (
	withDoor             = "published"
	withDoorAnyCopies    = "published-any-copies"
	withoutDoor          = "unpublished"
	withoutDoorAnyCopies = "unpublished-any-copies"
)

var kindNetworkPolicy = mustKind("networking.k8s.io/v1", "NetworkPolicy")

// planck is one of Planck's files, with the test's own namespace in it.
func planck(t *testing.T, name, ns string) string {
	t.Helper()
	const theirs = "\n  namespace: my-platform\n"
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "planck", "translate", "testdata", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	out := strings.ReplaceAll(string(b), theirs, "\n  namespace: "+ns+"\n")
	if strings.Count(out, "\nkind: ") != strings.Count(out, "\n  namespace: "+ns+"\n") {
		t.Fatalf("%s has a document whose namespace was not replaced", name)
	}
	return out
}

// applyStream is farcast's forced Apply of every document of a stream.
func (r *realAPI) applyStream(t *testing.T, stream string) {
	t.Helper()
	docs, err := SplitStream([]byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		_, err := r.c.Apply(t.Context(), d, true)
		r.check(t, err, "Apply of "+d.Kind.Kind+" "+d.Name)
	}
}

// shape is what the door adds to an application, as the server stores it.
type shape struct {
	containers, volumes, ports []string
	replicas                   any
	generation                 int64
}

func (r *realAPI) shape(t *testing.T, ns string) shape {
	t.Helper()
	d := r.raw(t, kindDeployment.Path(ns, publishedApp))
	s := r.raw(t, kindService.Path(ns, publishedApp))
	generation, _ := field(d, "metadata", "generation").(float64)
	return shape{
		containers: itemNames(field(d, "spec", "template", "spec", "containers")),
		volumes:    itemNames(field(d, "spec", "template", "spec", "volumes")),
		ports:      itemNames(field(s, "spec", "ports")),
		replicas:   field(d, "spec", "replicas"),
		generation: int64(generation),
	}
}

// hasDoor checks that the door is there whole: its container beside the
// application's, its three volumes and its port on the Service.
func (s shape) hasDoor(t *testing.T, when string) {
	t.Helper()
	if want := []string{doorContainer, publishedApp}; !slices.Equal(slices.Sorted(slices.Values(s.containers)), want) {
		t.Errorf("%s: the containers are %v, want %v in any order", when, s.containers, want)
	}
	if len(s.volumes) != 3 {
		t.Errorf("%s: the volumes are %v, want the door's three", when, s.volumes)
	}
	if !slices.Contains(s.ports, doorPortName) || len(s.ports) != 2 {
		t.Errorf("%s: the Service's ports are %v, want the application's and the door's", when, s.ports)
	}
}

func (s shape) log(t *testing.T, when string) {
	t.Helper()
	fact(t, "%s: containers %v; volumes %v; Service ports %v; replicas %v; generation %d", when, s.containers, s.volumes, s.ports, s.replicas, s.generation)
}

// TestDoorSurvivesAForcedRun: the first of P1's five. The door is part of what
// farcast renders for a published application, so a forced run keeps it whole.
// The second run is the same document, and must move nothing: a generation
// that moves is a restart of a public site at every run.
func TestDoorSurvivesAForcedRun(t *testing.T) {
	r := openRealAPI(t)
	ns := r.runNamespace(t, "door-run")
	r.applyStream(t, planck(t, withoutDoor, ns))
	before := r.shape(t, ns)
	before.log(t, "before it is published")
	if len(before.containers) != 1 {
		t.Fatalf("an unpublished application has the containers %v", before.containers)
	}
	r.applyStream(t, planck(t, withDoor, ns))
	published := r.shape(t, ns)
	published.log(t, "published")
	published.hasDoor(t, "published")
	r.applyStream(t, planck(t, withDoor, ns))
	again := r.shape(t, ns)
	again.log(t, "after a forced run of the same commit")
	again.hasDoor(t, "after a forced run")
	if again.generation != published.generation {
		t.Errorf("an unchanged forced apply moved the generation from %d to %d: the site would restart at every run", published.generation, again.generation)
	}
}

// TestDoorSurvivesAStopToZeroAndBack: the second. TechnoCore stops an
// application by writing /scale, and a run brings it back. The door must be
// there while it is stopped and after it is back.
func TestDoorSurvivesAStopToZeroAndBack(t *testing.T) {
	r := openRealAPI(t)
	ns := r.runNamespace(t, "door-stop")
	k := r.kernel(t, ns)
	r.applyStream(t, planck(t, withDoor, ns))
	r.check(t, k.Scale(t.Context(), ns, publishedApp, 0), "the kernel's Scale to 0")
	stopped := r.shape(t, ns)
	stopped.log(t, "stopped by the kernel")
	stopped.hasDoor(t, "stopped")
	if stopped.replicas != float64(0) {
		t.Errorf("spec.replicas reads %v after the kernel's Scale to 0", stopped.replicas)
	}
	r.applyStream(t, planck(t, withDoor, ns))
	back := r.shape(t, ns)
	back.log(t, "after a run brought it back")
	back.hasDoor(t, "after it is back")
	if back.replicas != float64(1) {
		t.Errorf("spec.replicas reads %v after the run, want 1", back.replicas)
	}
}

// TestApplyWithoutTheDoorRemovesIt: the third. Closing an application applies
// the document without the door, and nothing of it may stay: not the
// container, not a volume that names a deleted Secret, not the port, not the
// waiting before a stop.
func TestApplyWithoutTheDoorRemovesIt(t *testing.T) {
	r := openRealAPI(t)
	ns := r.runNamespace(t, "door-gone")
	r.applyStream(t, planck(t, withDoor, ns))
	r.shape(t, ns).hasDoor(t, "published")
	r.applyStream(t, planck(t, withoutDoor, ns))
	after := r.shape(t, ns)
	after.log(t, "after an apply without the door")
	if !slices.Equal(after.containers, []string{publishedApp}) {
		t.Errorf("stuck field: the containers are %v", after.containers)
	}
	if len(after.volumes) != 0 {
		t.Errorf("stuck field: the volumes are %v", after.volumes)
	}
	if len(after.ports) != 1 || slices.Contains(after.ports, doorPortName) {
		t.Errorf("stuck field: the Service's ports are %v", after.ports)
	}
	d := r.raw(t, kindDeployment.Path(ns, publishedApp))
	if hook := field(container(d, publishedApp), "lifecycle"); hook != nil {
		t.Error("stuck field: the application still waits before it stops")
	}
	grace := field(d, "spec", "template", "spec", "terminationGracePeriodSeconds")
	fact(t, "the grace period without a door: %v", grace)
	if grace != float64(30) {
		t.Errorf("stuck field: the grace period is %v, not the server's default of 30", grace)
	}
}

// TestRenewedCertificateSurvivesTheNextApply: the fourth. The renewer writes
// the certificate and its key into a Secret that farcast made empty. farcast
// applies that empty Secret again at every publish and redeploy, and must not
// erase them.
func TestRenewedCertificateSurvivesTheNextApply(t *testing.T) {
	r := openRealAPI(t)
	ns := r.runNamespace(t, "door-cert")
	empty := planck(t, "published-certificate-secret", ns)
	r.applyStream(t, empty)
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	written := map[string]any{"tls.crt": b64("realapi-marker-certificate"), "tls.key": b64("realapi-marker-key")}
	patch, err := json.Marshal(map[string]any{"data": written})
	if err != nil {
		t.Fatal(err)
	}
	r.check(t, r.mergePatch(t.Context(), kindSecret, ns, certificateSecret, patch, renewerManager), "the renewer's write")
	for _, when := range []string{"after farcast's next apply", "after one more"} {
		r.applyStream(t, empty)
		s := r.raw(t, kindSecret.Path(ns, certificateSecret))
		data, _ := field(s, "data").(map[string]any)
		fact(t, "%s: the Secret holds the keys %v; entries %v", when, keysOf(data), entryNames(r.object(t, kindSecret, ns, certificateSecret).Metadata))
		for k, v := range written {
			if data[k] != v {
				t.Errorf("%s: %s is gone or changed", when, k)
			}
		}
	}
}

// TestApplyWithoutReplicasKeepsAStoppedApplication: the fifth. `publish rm`
// and `redeploy` never start a stopped application, so they leave the number
// of copies out of the document. Server-side apply removes a field its manager
// owned and drops, and the server then sets its default, 1. Whether that
// happens after the kernel's /scale write is what this test asks. A second
// apply follows, because a first one can change who owns the field.
func TestApplyWithoutReplicasKeepsAStoppedApplication(t *testing.T) {
	r := openRealAPI(t)
	for name, file := range map[string]string{"redeploy": withDoorAnyCopies, "publish rm": withoutDoorAnyCopies} {
		t.Run(name, func(t *testing.T) {
			ns := r.runNamespace(t, "copies-"+strings.ReplaceAll(name, " ", "-"))
			k := r.kernel(t, ns)
			r.applyStream(t, planck(t, withDoor, ns))
			r.check(t, k.Scale(t.Context(), ns, publishedApp, 0), "the kernel's Scale to 0")
			for _, when := range []string{"after an apply without replicas", "after one more"} {
				r.applyStream(t, planck(t, file, ns))
				s := r.shape(t, ns)
				s.log(t, when)
				if s.replicas != float64(0) {
					t.Errorf("%s: a stopped application has %v copies", when, s.replicas)
				}
			}
		})
	}
	t.Run("one that runs", func(t *testing.T) {
		ns := r.runNamespace(t, "copies-runs")
		r.applyStream(t, planck(t, withDoor, ns))
		r.applyStream(t, planck(t, withDoorAnyCopies, ns))
		s := r.shape(t, ns)
		s.log(t, "a running application after an apply without replicas")
		if s.replicas != float64(1) {
			t.Errorf("a running application has %v copies after the apply, want 1", s.replicas)
		}
	})
}

// TestClosedPolicyAdmitsNobody is not one of the five. Unpublishing applies
// the entrance's policy with no `ingress`, because farcast deletes no policy.
// The admitted entrance must be gone from the stored object, and the kind of
// policy must still be Ingress: without it the policy would restrict nothing.
func TestClosedPolicyAdmitsNobody(t *testing.T) {
	r := openRealAPI(t)
	ns := r.runNamespace(t, "door-policy")
	path := kindNetworkPolicy.Path(ns, entrancePolicy)
	open, closed := planck(t, "published-policy", ns), planck(t, "published-policy-closed", ns)
	r.applyStream(t, open)
	if rules, _ := field(r.raw(t, path), "spec", "ingress").([]any); len(rules) != 1 {
		t.Fatalf("the open policy has %d rules, want 1", len(rules))
	}
	r.applyStream(t, closed)
	stored := r.raw(t, path)
	rules, _ := field(stored, "spec", "ingress").([]any)
	types, _ := field(stored, "spec", "policyTypes").([]any)
	fact(t, "the closed policy: %d rules, types %v, generation %v", len(rules), types, field(stored, "metadata", "generation"))
	if len(rules) != 0 {
		t.Error("stuck field: the closed policy still admits the entrance")
	}
	if !slices.Contains(types, any("Ingress")) {
		t.Error("the closed policy no longer restricts what comes in")
	}
	r.applyStream(t, closed)
	if again := field(r.raw(t, path), "metadata", "generation"); again != field(stored, "metadata", "generation") {
		t.Errorf("an unchanged closed policy moved its generation to %v", again)
	}
}
