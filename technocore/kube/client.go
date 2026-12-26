package kube

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The in-cluster contract: the API server's address arrives as environment,
// and the identity as files the kubelet maintains.
const (
	tokenFile     = "/var/run/secrets/kubernetes.io/serviceaccount/token"
	caFile        = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
	namespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
)

// FieldManager is the field manager the kernel names, explicitly, on every
// write it makes: Scale, SaveConfigMap's PUT and POST, and SetRequests, so
// the server never derives one from the User-Agent (ADR 0023 M2.7). The
// server records the kernel's main-resource writes under technocore. Its
// Scale names technocore too, but a Scale of 0, the only one the kernel
// makes, was recorded under no manager on v1.36.2. Reads carry no field
// manager.
const FieldManager = "technocore"

var (
	// ErrNotFound and friends let callers branch on what went wrong without
	// parsing prose. They are the small part of client-go's error taxonomy
	// this client actually needs.
	ErrNotFound     = errors.New("kube: object not found")
	ErrForbidden    = errors.New("kube: forbidden")
	ErrUnauthorized = errors.New("kube: unauthorized")
	ErrConflict     = errors.New("kube: conflict")
)

// APIError carries the server's own Status object, so a log line can say what
// the API server said rather than what this package guessed.
type APIError struct {
	Status Status
}

func (e *APIError) Error() string {
	msg := e.Status.Message
	if msg == "" {
		msg = e.Status.Reason
	}
	if msg == "" {
		msg = http.StatusText(e.Status.Code)
	}
	return fmt.Sprintf("kube: api error %d: %s", e.Status.Code, msg)
}

// Unwrap derives the sentinel from the status code rather than from a stored
// field.
//
// That is not a stylistic choice. APIError is exported, so callers construct
// one — in a fake, in a test, in a wrapper — and a sentinel held in an
// unexported field would make every externally-built APIError silently fail
// errors.Is. The type would look usable and behave wrongly, which is the worst
// available combination. Deriving it means an APIError built anywhere unwraps
// the same way.
func (e *APIError) Unwrap() error {
	switch e.Status.Code {
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusConflict:
		return ErrConflict
	}
	return nil
}

// Client talks to the Kubernetes API server over HTTPS and JSON.
//
// It is deliberately small — see [ADR 0009] decision 3. The scope is: list
// pods and deployments, and patch a deployment's scale subresource. It polls;
// it does not watch. For a kernel, a loop that cannot silently stop
// reconciling is worth more than freshness measured in seconds.
//
// [ADR 0009]: ../../docs/adr/0009-technocore-kernel-and-cost-metering.md
type Client struct {
	base      *url.URL
	http      *http.Client
	tokenPath string
	namespace string

	// manager is what writes are named as when it is not FieldManager.
	manager string
}

// As is a copy of the client whose writes the server records under another name.
// The kernel's client is not the only one of FarCast's in the cluster: the
// certificate renewer writes too (ADR 0026 decision 8), and whoever reads an
// object must see which of the two it was.
func (c *Client) As(manager string) *Client {
	other := *c
	other.manager = manager
	return &other
}

// InCluster builds a Client from the ServiceAccount the pod is running as.
func InCluster() (*Client, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, errors.New("kube: not running in a cluster (KUBERNETES_SERVICE_HOST/PORT unset)")
	}
	caPEM, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("kube: read the cluster CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("kube: the cluster CA file contains no usable certificate")
	}
	ns, err := os.ReadFile(namespaceFile)
	if err != nil {
		return nil, fmt.Errorf("kube: read the pod's namespace: %w", err)
	}

	base, err := url.Parse("https://" + net(host, port))
	if err != nil {
		return nil, fmt.Errorf("kube: build the API server URL: %w", err)
	}
	return &Client{
		base:      base,
		tokenPath: tokenFile,
		namespace: strings.TrimSpace(string(ns)),
		http: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			},
		},
	}, nil
}

// New builds a Client against an explicit endpoint. It exists for tests and
// for a caller that has already established trust; InCluster is the
// production path.
func New(endpoint, tokenPath, namespace string, hc *http.Client) (*Client, error) {
	base, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("kube: parse endpoint: %w", err)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{base: base, tokenPath: tokenPath, namespace: namespace, http: hc}, nil
}

// Namespace is the namespace this pod runs in.
func (c *Client) Namespace() string { return c.namespace }

// ListPods returns the pods in a namespace, optionally narrowed by a label
// selector such as "app.kubernetes.io/managed-by=farcast".
func (c *Client) ListPods(ctx context.Context, namespace, selector string) ([]Pod, error) {
	var out PodList
	path := fmt.Sprintf("/api/v1/namespaces/%s/pods", url.PathEscape(namespace))
	if err := c.get(ctx, path, selector, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// ListDeployments returns the deployments in a namespace.
func (c *Client) ListDeployments(ctx context.Context, namespace, selector string) ([]Deployment, error) {
	var out DeploymentList
	path := fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments", url.PathEscape(namespace))
	if err := c.get(ctx, path, selector, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// Scale sets a deployment's replica count through the scale subresource,
// named as FieldManager's write.
//
// A merge patch against /scale, rather than a full update of the Deployment:
// an update would require reading the object, changing one field and writing
// the whole thing back, which races with every other writer and is how a
// controller silently reverts somebody else's change. A merge patch touches
// the one field it names.
func (c *Client) Scale(ctx context.Context, namespace, name string, replicas int) error {
	if replicas < 0 {
		return fmt.Errorf("kube: replicas must not be negative, got %d", replicas)
	}
	path := fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments/%s/scale",
		url.PathEscape(namespace), url.PathEscape(name))
	body := fmt.Sprintf(`{"spec":{"replicas":%d}}`, replicas)
	return c.do(ctx, http.MethodPatch, path, "", "application/merge-patch+json", []byte(body), nil)
}

// GetService reads one Service. A missing one is ErrNotFound.
func (c *Client) GetService(ctx context.Context, namespace, name string) (*Service, error) {
	var out Service
	path := fmt.Sprintf("/api/v1/namespaces/%s/services/%s",
		url.PathEscape(namespace), url.PathEscape(name))
	if err := c.get(ctx, path, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetConfigMap reads a ConfigMap. A missing one is ErrNotFound, which callers
// are expected to treat as "no checkpoint yet" rather than as a failure.
func (c *Client) GetConfigMap(ctx context.Context, namespace, name string) (*ConfigMap, error) {
	var out ConfigMap
	path := fmt.Sprintf("/api/v1/namespaces/%s/configmaps/%s",
		url.PathEscape(namespace), url.PathEscape(name))
	if err := c.get(ctx, path, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SaveConfigMap writes a ConfigMap, creating it if it does not exist: a PUT,
// then a POST when the PUT finds none, each named as FieldManager's write.
//
// An update carries the ResourceVersion the caller read, so a concurrent
// writer produces ErrConflict rather than silently overwriting. TechnoCore
// runs a single replica precisely so this never happens; the check is what
// makes a second replica fail loudly instead of quietly double-counting a
// cost ledger.
func (c *Client) SaveConfigMap(ctx context.Context, namespace string, cm ConfigMap) error {
	cm.Kind, cm.APIVersion = "ConfigMap", "v1"
	cm.Metadata.Namespace = namespace
	body, err := json.Marshal(cm)
	if err != nil {
		return fmt.Errorf("kube: encode configmap: %w", err)
	}
	base := fmt.Sprintf("/api/v1/namespaces/%s/configmaps", url.PathEscape(namespace))
	one := base + "/" + url.PathEscape(cm.Metadata.Name)

	err = c.do(ctx, http.MethodPut, one, "", "application/json", body, nil)
	if errors.Is(err, ErrNotFound) {
		return c.do(ctx, http.MethodPost, base, "", "application/json", body, nil)
	}
	return err
}

// GetSecret reads a Secret. A missing one is ErrNotFound.
func (c *Client) GetSecret(ctx context.Context, namespace, name string) (*Secret, error) {
	var out Secret
	path := fmt.Sprintf("/api/v1/namespaces/%s/secrets/%s",
		url.PathEscape(namespace), url.PathEscape(name))
	if err := c.get(ctx, path, "", &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PatchSecret changes some of a Secret's keys and leaves the others alone. A
// key whose value is nil is taken away.
//
// version is the ResourceVersion that the caller read. If anybody has written
// since then, nothing is changed and the answer is ErrConflict. The Secret must
// exist: a patch creates nothing. now is its new ResourceVersion.
//
// An error can hold what the server answered, and a server can quote what it
// was sent. So a caller never logs it or writes it down.
func (c *Client) PatchSecret(ctx context.Context, namespace, name, version string, change map[string][]byte) (now string, err error) {
	data := map[string]any{}
	for key, value := range change {
		data[key] = nil
		if value != nil {
			data[key] = value // as base64, which is what the API wants
		}
	}
	return c.patchData(ctx, "secrets", namespace, name, version, data)
}

// PatchConfigMap sets some of a ConfigMap's keys, by the same rules as
// PatchSecret.
func (c *Client) PatchConfigMap(ctx context.Context, namespace, name, version string, change map[string]string) (now string, err error) {
	data := map[string]any{}
	for key, value := range change {
		data[key] = value
	}
	return c.patchData(ctx, "configmaps", namespace, name, version, data)
}

func (c *Client) patchData(ctx context.Context, kind, namespace, name, version string, data map[string]any) (string, error) {
	if version == "" {
		return "", errors.New("kube: a change to an object's data must name the version that was read")
	}
	body, err := json.Marshal(map[string]any{
		"metadata": map[string]string{"resourceVersion": version}, "data": data,
	})
	if err != nil {
		return "", fmt.Errorf("kube: encode the change: %w", err)
	}
	var out struct {
		Metadata ObjectMeta `json:"metadata"`
	}
	path := fmt.Sprintf("/api/v1/namespaces/%s/%s/%s", url.PathEscape(namespace), kind, url.PathEscape(name))
	err = c.do(ctx, http.MethodPatch, path, "", "application/merge-patch+json", body, &out)
	return out.Metadata.ResourceVersion, err
}

func (c *Client) get(ctx context.Context, path, selector string, out any) error {
	return c.do(ctx, http.MethodGet, path, selector, "", nil, out)
}

// do sends one request. Its query is the label selector, when one is set, and
// the client's field manager on every method but GET: FieldManager, or what As
// says. So every write names who made it and no read does.
func (c *Client) do(ctx context.Context, method, path, selector, contentType string, body []byte, out any) error {
	u := *c.base
	u.Path = path
	q := url.Values{}
	if selector != "" {
		q.Set("labelSelector", selector)
	}
	if method != http.MethodGet {
		q.Set("fieldManager", cmp.Or(c.manager, FieldManager))
	}
	u.RawQuery = q.Encode()

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return fmt.Errorf("kube: build request: %w", err)
	}

	// The token is read per request, never cached for the process lifetime.
	// A projected ServiceAccount token is rotated by the kubelet while the
	// pod runs, so a client that reads it once works perfectly until it
	// abruptly does not — 401s an hour in, from a process that has been
	// healthy since start-up. Re-reading a small file is the cheap half of
	// that trade.
	token, err := c.token()
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("kube: %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("kube: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return apiError(resp.StatusCode, payload)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return fmt.Errorf("kube: decode %s: %w", path, err)
	}
	return nil
}

func (c *Client) token() (string, error) {
	if c.tokenPath == "" {
		return "", nil
	}
	b, err := os.ReadFile(c.tokenPath)
	if err != nil {
		return "", fmt.Errorf("kube: read the service account token: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// apiError turns a non-2xx into a typed error. The body is a Status object
// when the API server produced it; when something in front of the API server
// produced it (a proxy, a sidecar) the body is not JSON, and the HTTP code is
// still worth reporting rather than losing to a decode failure.
func apiError(code int, payload []byte) error {
	st := Status{Code: code}
	if err := json.Unmarshal(payload, &st); err != nil || st.Code == 0 {
		st = Status{Code: code, Message: strings.TrimSpace(string(payload))}
	}
	return &APIError{Status: st}
}

func net(host, port string) string {
	if strings.Contains(host, ":") { // IPv6 literal
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

// SetRequests changes one container's resource requests on a Deployment, and
// stamps the object with the caller's annotations in the same patch, named as
// FieldManager's write.
//
// A STRATEGIC merge patch, not a plain one: containers are a list, and a plain
// merge patch on a list replaces the whole list — which would delete every
// container the patch did not name. Kubernetes merges this one by the
// container's `name`, so a patch that names one container leaves the others
// exactly as they were. That distinction is the difference between resizing a
// sidecar's neighbour and deleting it.
//
// The annotations ride the same patch deliberately. They record that the
// kernel changed this workload and when, and a stamp written separately could
// be lost while the resize landed — leaving a workload that has been adapted
// and does not say so, which the cooldown would then ignore.
// It returns the requests the cluster actually STORED, which is not always
// what was asked for.
func (c *Client) SetRequests(ctx context.Context, namespace, name, container string, cpuMilli, memMiB int, annotations map[string]string) (storedCPUMilli, storedMemMiB int, err error) {
	if container == "" {
		return 0, 0, errors.New("kube: a resize must name the container it changes")
	}
	if cpuMilli <= 0 || memMiB <= 0 {
		return 0, 0, fmt.Errorf("kube: refusing a request of %dm/%dMi for %s/%s", cpuMilli, memMiB, namespace, name)
	}
	patch := map[string]any{
		"spec": map[string]any{
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{map[string]any{
						"name": container,
						"resources": map[string]any{
							"requests": map[string]string{
								"cpu":    fmt.Sprintf("%dm", cpuMilli),
								"memory": fmt.Sprintf("%dMi", memMiB),
							},
						},
					}},
				},
			},
		},
	}
	if len(annotations) > 0 {
		patch["metadata"] = map[string]any{"annotations": annotations}
	}
	body, err := json.Marshal(patch)
	if err != nil {
		return 0, 0, fmt.Errorf("kube: encode the resize patch: %w", err)
	}
	path := fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments/%s",
		url.PathEscape(namespace), url.PathEscape(name))

	// The API server returns the object as STORED, after every mutating
	// admission controller has had it. That is not a detail: GKE Autopilot
	// rewrites a request below its own floor, in the Deployment's pod
	// template, so a patch can be accepted and the workload still not carry
	// what was asked for. The 5.2 walk watched the kernel ask for 25m, be
	// answered 200, and log a resize to a value the cluster had already
	// replaced with 50m — twice, two minutes apart, because it then read 50m
	// back and asked again.
	//
	// Reading the answer is what turns that from a silent loop into a fact
	// the caller can report.
	var stored Deployment
	if err := c.do(ctx, http.MethodPatch, path, "", "application/strategic-merge-patch+json", body, &stored); err != nil {
		return 0, 0, err
	}
	for _, ct := range stored.Spec.Template.Spec.Containers {
		if ct.Name != container {
			continue
		}
		cpu, mem, err := containerRequests(ct)
		if err != nil {
			return 0, 0, fmt.Errorf("kube: %s/%s stored an unreadable request: %w", namespace, name, err)
		}
		return cpu, mem, nil
	}
	return 0, 0, fmt.Errorf("kube: %s/%s has no container %q after the patch", namespace, name, container)
}
