package kube_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/kube"
	"github.com/sofmon/farcast/farsight/cli/internal/kube/kubetest"
	tkube "github.com/sofmon/farcast/technocore/kube"
)

// TestAFederatedCallersAccountIsInNoAnswer (ADR 0024 M3b.12, F8): through
// the reader's federated credential, the cluster fake's real RBAC 403, which
// names the reader's service account, and a Warning that names it upper-cased
// and another account, keep no account: the error and the warnings carry the
// verb, the resource and the namespace, with the account withheld. The
// cluster still saw the call as the account (its recorded As), so the
// refusal was the account's.
func TestAFederatedCallersAccountIsInNoAnswer(t *testing.T) {
	fake, _, cred := wireReaderRig(t)
	s := kubetest.New(t, kubetest.WithFederation(fake), kubetest.WithRBAC(wireReaderSA, wireNamespacesRBAC(wireReaderSA)),
		kubetest.WithWarnings(func(r kubetest.Request) []string {
			return []string{"impersonated " + strings.ToUpper(wireReaderSA) + " for Owner@Example.Com"}
		}))
	c := fedClusterClient(t, s, cred, kube.Reader)
	_, err := c.ListPods(t.Context(), "web", "")
	var ae *kube.APIError
	if !errors.Is(err, tkube.ErrForbidden) || !errors.As(err, &ae) || !ae.KubernetesStatus {
		t.Fatalf("the read not granted: %v; want an RBAC 403", err)
	}
	want := `kube: GET /api/v1/namespaces/web/pods: 403 Forbidden: pods is forbidden: User "` + kube.MsgAccountWithheld +
		`" cannot list resource "pods" in API group "" in the namespace "web"`
	if err.Error() != want {
		t.Errorf("err = %q\nwant %q", err, want)
	}
	if got := c.Warnings(); len(got) != 1 || got[0] != "impersonated "+kube.MsgAccountWithheld+" for "+kube.MsgAccountWithheld {
		t.Errorf("warnings = %q, want the accounts withheld", got)
	}
	for _, s := range append([]string{err.Error(), ae.Status.Message}, c.Warnings()...) {
		if strings.Contains(s, "@") {
			t.Errorf("an answer's words carry an account: %q", s)
		}
	}
	reqs := s.Requests()
	if len(reqs) == 0 || reqs[len(reqs)-1].As != wireReaderSA || reqs[len(reqs)-1].Path != "/api/v1/namespaces/web/pods" {
		t.Errorf("the cluster saw %+v, want the pods' list as the reader's account", reqs)
	}
}
