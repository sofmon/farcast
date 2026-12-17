package gke

// ADR 0024 M3b.12, F8: no error this adapter returns carries an account that
// Google's words named. Artifact Registry's, IAM's and Resource Manager's
// REST errors (parseAPIError) and their long-running operations
// (operationOutcome), the container API's two operation errors, and every
// error its client's calls return (withheldStatus) withhold each account,
// whatever its case, and keep the rest of the words.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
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

// m3b12dAccount is the caller's account as Google might name it, in mixed
// case, and m3b12dMember another, as a policy member.
const (
	m3b12dAccount = "Farcast-Writer-0a1b2c3d@Proj-01.IAM.GServiceAccount.COM"
	m3b12dMember  = "serviceAccount:Reader.One@proj-01.iam.gserviceaccount.com"
	// m3b12dHidden is a value only the dropped details carry.
	m3b12dHidden = "projects/hidden-proj-417"
)

// noAccount fails t when s holds an @, or either account in any case.
func noAccount(t *testing.T, what, s string) {
	t.Helper()
	low := strings.ToLower(s)
	for _, a := range []string{m3b12dAccount, "reader.one@proj-01.iam.gserviceaccount.com"} {
		if strings.Contains(low, strings.ToLower(a)) {
			t.Errorf("%s carries the account %q: %q", what, a, s)
		}
	}
	if strings.Contains(s, "@") {
		t.Errorf("%s carries an @: %q", what, s)
	}
}

// TestGoogleRESTErrorsWithholdAccounts: a REST error whose message names
// accounts, in any case, keeps its code, its status and its other words,
// with each account withheld; so does a long-running operation's error.
func TestGoogleRESTErrorsWithholdAccounts(t *testing.T) {
	body := `{"error":{"code":403,"message":"Permission 'iam.serviceAccounts.actAs' denied on ` + m3b12dAccount +
		` to grant ` + m3b12dMember + `","status":"PERMISSION_DENIED"}}`
	err := parseAPIError(http.StatusForbidden, []byte(body))
	want := "cloud API error 403 PERMISSION_DENIED: Permission 'iam.serviceAccounts.actAs' denied on " +
		msgAccountWithheld + " to grant serviceAccount:" + msgAccountWithheld
	if err.Error() != want || !isHTTPStatus(err, http.StatusForbidden) {
		t.Errorf("parseAPIError = %q\nwant %q, and a 403", err, want)
	}
	noAccount(t, "parseAPIError", err.Error())

	done, err := operationOutcome(&operationResource{Name: "projects/p/locations/l/operations/o",
		Error: &statusResource{Code: 7, Message: "caller " + strings.ToUpper(m3b12dAccount) + " lacks artifactregistry.repositories.create"}})
	if want := "operation projects/p/locations/l/operations/o failed: caller " + msgAccountWithheld +
		" lacks artifactregistry.repositories.create (code 7)"; !done || err == nil || err.Error() != want {
		t.Errorf("operationOutcome = %v, %v\nwant true, %q", done, err, want)
	}
	if msgAccountWithheld != "(account withheld)" {
		t.Errorf("msgAccountWithheld = %q", msgAccountWithheld)
	}
	// Only the shape of an account: an @ with no dotted domain is kept.
	if got := withholdAccounts("member user@localhost and a@b.1"); got != "member user@localhost and a@b.1" {
		t.Errorf("withholdAccounts kept %q", got)
	}
}

// accountsManager is a loopback ClusterManager whose answers name the
// caller's account: each method answers its err when set, else the
// operation or cluster it holds.
type accountsManager struct {
	containerpb.UnimplementedClusterManagerServer
	mu    sync.Mutex
	calls []string
	err   map[string]error
	op    *containerpb.Operation
}

func (m *accountsManager) answer(method string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, method)
	return m.err[method]
}

func (m *accountsManager) ListClusters(context.Context, *containerpb.ListClustersRequest) (*containerpb.ListClustersResponse, error) {
	if err := m.answer("ListClusters"); err != nil {
		return nil, err
	}
	return &containerpb.ListClustersResponse{}, nil
}

func (m *accountsManager) GetCluster(context.Context, *containerpb.GetClusterRequest) (*containerpb.Cluster, error) {
	if err := m.answer("GetCluster"); err != nil {
		return nil, err
	}
	return &containerpb.Cluster{Status: containerpb.Cluster_RUNNING}, nil
}

func (m *accountsManager) CreateCluster(context.Context, *containerpb.CreateClusterRequest) (*containerpb.Operation, error) {
	if err := m.answer("CreateCluster"); err != nil {
		return nil, err
	}
	return &containerpb.Operation{Name: "op-create"}, nil
}

func (m *accountsManager) DeleteCluster(context.Context, *containerpb.DeleteClusterRequest) (*containerpb.Operation, error) {
	if err := m.answer("DeleteCluster"); err != nil {
		return nil, err
	}
	return m.op, nil
}

func (m *accountsManager) GetOperation(context.Context, *containerpb.GetOperationRequest) (*containerpb.Operation, error) {
	if err := m.answer("GetOperation"); err != nil {
		return nil, err
	}
	return m.op, nil
}

// deniedNaming is a PermissionDenied status, as GKE words one, naming the
// caller in mixed case, with a detail whose words name a reason and a value
// nothing else carries. GKE's own detail is an ErrorInfo; any message does
// here, and containerpb's StatusCondition keeps this test to the module's
// direct dependencies.
func deniedNaming(t *testing.T, permission string) error {
	t.Helper()
	st, err := status.New(codes.PermissionDenied, "Required \""+permission+"\" permission(s) for \"projects/p\"; caller "+m3b12dAccount).
		WithDetails(&containerpb.StatusCondition{Message: "IAM_PERMISSION_DENIED for " + m3b12dHidden})
	if err != nil {
		t.Fatal(err)
	}
	return st.Err()
}

// accountsCluster is a gkeClient over a loopback gRPC server serving m.
func accountsCluster(t *testing.T, m *accountsManager) *gkeClient {
	t.Helper()
	quietGoogleEnvironment(t)
	cert, pool := loopbackTLS(t)
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})))
	containerpb.RegisterClusterManagerServer(srv, m)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)
	src := &sequenceTokens{steps: []tokenStep{{value: "ya29.one", ttl: time.Hour}}}
	c, err := dialCluster(planck.Config{Project: "proj", Tokens: src},
		option.WithEndpoint(lis.Addr().String()),
		option.WithGRPCDialOption(grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}))),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.svc.Close() })
	return c
}

// TestTheContainerClientsErrorsWithholdAccounts: over a loopback gRPC
// server, each of validate, get, create, delete and operationDone refused
// PermissionDenied with a message naming the caller in mixed case returns
// an error with no account, whose status code is still PermissionDenied and
// whose ErrorInfo detail, which gax's text prints after the message, is
// dropped. A NotFound naming the account still reads as absent in get and
// delete. The two operation errors withhold the account too.
func TestTheContainerClientsErrorsWithholdAccounts(t *testing.T) {
	ref := planck.ClusterRef{Name: "demo", Location: "us-central1"}
	calls := map[string]func(ctx context.Context, c *gkeClient) error{
		"validate": func(ctx context.Context, c *gkeClient) error { return c.validate(ctx) },
		"get": func(ctx context.Context, c *gkeClient) error {
			_, _, err := c.get(ctx, ref)
			return err
		},
		"create": func(ctx context.Context, c *gkeClient) error {
			return c.create(ctx, createInput{Name: "demo", Location: "us-central1", Autopilot: true})
		},
		"delete": func(ctx context.Context, c *gkeClient) error {
			_, err := c.delete(ctx, ref)
			return err
		},
		"operationDone": func(ctx context.Context, c *gkeClient) error {
			_, err := c.operationDone(ctx, "projects/proj/locations/us-central1/operations/op-1")
			return err
		},
	}
	methods := map[string]string{"validate": "ListClusters", "get": "GetCluster", "create": "CreateCluster",
		"delete": "DeleteCluster", "operationDone": "GetOperation"}
	for name, call := range calls {
		t.Run(name+" refused", func(t *testing.T) {
			m := &accountsManager{err: map[string]error{methods[name]: deniedNaming(t, "container.clusters."+name)}}
			c := accountsCluster(t, m)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			err := call(ctx, c)
			if err == nil {
				t.Fatal("no error, want the refusal")
			}
			if status.Code(err) != codes.PermissionDenied {
				t.Errorf("status.Code = %v, want PermissionDenied: %v", status.Code(err), err)
			}
			noAccount(t, name, err.Error())
			if strings.Contains(err.Error(), m3b12dHidden) || strings.Contains(err.Error(), "IAM_PERMISSION_DENIED") {
				t.Errorf("%s keeps the status's details: %q", name, err)
			}
			if st, _ := status.FromError(err); len(st.Details()) != 0 {
				t.Errorf("%s keeps %d details", name, len(st.Details()))
			}
			if !strings.Contains(err.Error(), `Required "container.clusters.`+name+`" permission(s) for "projects/p"; caller `+msgAccountWithheld) {
				t.Errorf("%s = %q, want the permission and the resource kept, the caller withheld", name, err)
			}
		})
	}

	for _, name := range []string{"get", "delete"} {
		t.Run(name+" of an absent cluster", func(t *testing.T) {
			m := &accountsManager{err: map[string]error{methods[name]: status.Error(codes.NotFound, "cluster not found for "+m3b12dAccount)}}
			c := accountsCluster(t, m)
			switch name {
			case "get":
				if _, exists, err := c.get(t.Context(), ref); exists || err != nil {
					t.Errorf("get = %v, %v; want absent, no error", exists, err)
				}
			case "delete":
				if op, err := c.delete(t.Context(), ref); op != "" || err != nil {
					t.Errorf("delete = %q, %v; want nothing to wait on, no error", op, err)
				}
			}
		})
	}

	failed := &containerpb.Operation{Name: "op-1", Status: containerpb.Operation_DONE,
		Error: status.New(codes.PermissionDenied, "the node account "+strings.ToLower(m3b12dAccount)+" may not be used").Proto()}
	t.Run("delete's operation failed", func(t *testing.T) {
		c := accountsCluster(t, &accountsManager{op: failed})
		_, err := c.delete(t.Context(), ref)
		if want := "operation op-1 failed: the node account " + msgAccountWithheld + " may not be used (code 7)"; err == nil || err.Error() != want {
			t.Errorf("delete = %v\nwant %q", err, want)
		}
	})
	t.Run("an operation that failed", func(t *testing.T) {
		c := accountsCluster(t, &accountsManager{op: failed})
		done, err := c.operationDone(t.Context(), "projects/proj/locations/us-central1/operations/op-1")
		if want := "operation projects/proj/locations/us-central1/operations/op-1 failed: the node account " + msgAccountWithheld +
			" may not be used (code 7)"; !done || err == nil || err.Error() != want {
			t.Errorf("operationDone = %v, %v\nwant true, %q", done, err, want)
		}
	})
	t.Run("a success is no error", func(t *testing.T) {
		c := accountsCluster(t, &accountsManager{op: &containerpb.Operation{Name: "op-1", Status: containerpb.Operation_DONE}})
		ctx := t.Context()
		if err := c.validate(ctx); err != nil {
			t.Errorf("validate = %v", err)
		}
		if err := c.create(ctx, createInput{Name: "demo", Location: "us-central1", Autopilot: true}); err != nil {
			t.Errorf("create = %v", err)
		}
		if _, exists, err := c.get(ctx, ref); !exists || err != nil {
			t.Errorf("get = %v, %v", exists, err)
		}
		if op, err := c.delete(ctx, ref); op != "" || err != nil {
			t.Errorf("delete = %q, %v", op, err)
		}
		if done, err := c.operationDone(ctx, "projects/proj/locations/us-central1/operations/op-1"); !done || err != nil {
			t.Errorf("operationDone = %v, %v", done, err)
		}
	})
	t.Run("a cancelled context keeps its code", func(t *testing.T) {
		c := accountsCluster(t, &accountsManager{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, _, err := c.get(ctx, ref)
		if status.Code(err) != codes.Canceled && !errors.Is(err, context.Canceled) {
			t.Errorf("get with a cancelled context = %v, want it cancelled", err)
		}
	})
}

// codeOK is an error whose status reads OK, which no failed call carries.
type codeOK struct{}

func (codeOK) Error() string { return "odd " + m3b12dAccount }
func (codeOK) GRPCStatus() *status.Status {
	return status.New(codes.OK, "odd "+m3b12dAccount)
}

// TestWithheldStatusRebuildsOnlyAStatus: a status error is rebuilt from its
// code and its message, the account withheld and the details dropped; a
// status whose code is OK is Unknown, never nil; an error that carries no
// status, a context's own or a wrapped one, a transport's, is returned as it
// is; nil is nil.
func TestWithheldStatusRebuildsOnlyAStatus(t *testing.T) {
	if withheldStatus(nil) != nil {
		t.Error("withheldStatus(nil) is not nil")
	}
	plain := []error{
		context.Canceled,
		fmt.Errorf("dial: %w", context.DeadlineExceeded),
		&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")},
		errors.New("no status: " + m3b12dAccount),
	}
	for _, e := range plain {
		if got := withheldStatus(e); got != e {
			t.Errorf("withheldStatus(%v) = %v, want it returned as it is", e, got)
		}
	}
	got := withheldStatus(deniedNaming(t, "container.clusters.get"))
	if status.Code(got) != codes.PermissionDenied || strings.Contains(got.Error(), "@") || strings.Contains(got.Error(), m3b12dHidden) {
		t.Errorf("a status error = %v", got)
	}
	if got := withheldStatus(codeOK{}); got == nil || status.Code(got) != codes.Unknown || strings.Contains(got.Error(), "@") {
		t.Errorf("a status of code OK = %v, want Unknown with the account withheld", got)
	}
}
