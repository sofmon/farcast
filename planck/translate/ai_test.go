package translate

import (
	"encoding/base64"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// withAI is sampleConfig with AI for its first app and not for its second.
func withAI() Config {
	c := sampleConfig()
	c.AICAPEM = []byte("-----BEGIN CERTIFICATE-----\nAICA\n-----END CERTIFICATE-----")
	c.AIServerName = "p42.allthing.farcast"
	c.AI = map[string]AppAI{"api": {
		CertPEM: []byte("-----BEGIN CERTIFICATE-----\nAPIAILEAF\n-----END CERTIFICATE-----"),
		KeyPEM:  []byte("-----BEGIN PRIVATE KEY-----\nAPIAIKEY\n-----END PRIVATE KEY-----\n\n"),
	}}
	return c
}

func TestAIReachesTheContainerAsTheSDKReadsIt(t *testing.T) {
	_, docs := render(t, withAI())
	cm := at(t, pick(t, docs, "ConfigMap", "api"), "data").(map[string]any)
	secret := at(t, pick(t, docs, "Secret", "api-egress"), "data").(map[string]any)

	for key, want := range map[string]string{
		"FARCAST_AI_ENDPOINT":    "https://allthing.farcast-system.svc.cluster.local:8443",
		"FARCAST_AI_SERVER_NAME": "p42.allthing.farcast",
		"FARCAST_AI_CA":          "-----BEGIN CERTIFICATE-----\nAICA\n-----END CERTIFICATE-----\n",
	} {
		if got := cm[key]; got != want {
			t.Errorf("ConfigMap %s = %q, want %q", key, got, want)
		}
	}
	for key, want := range map[string]string{
		"FARCAST_AI_CLIENT_CERT": "-----BEGIN CERTIFICATE-----\nAPIAILEAF\n-----END CERTIFICATE-----\n",
		"FARCAST_AI_CLIENT_KEY":  "-----BEGIN PRIVATE KEY-----\nAPIAIKEY\n-----END PRIVATE KEY-----\n",
	} {
		if _, ok := cm[key]; ok {
			t.Errorf("%s is in the ConfigMap", key)
		}
		got, err := base64.StdEncoding.DecodeString(fmt.Sprint(secret[key]))
		if err != nil || string(got) != want {
			t.Errorf("Secret %s = %q, %v", key, got, err)
		}
	}
}

// The variables this package renders are exactly the ones the SDK reads. Each
// side would work alone with a name the other does not know, and the
// application would report AI as absent or broken.
func TestAIVariablesAreTheOnesTheSDKReads(t *testing.T) {
	src, err := os.ReadFile("../../sdk/go/aiclient.go")
	if err != nil {
		t.Fatal(err)
	}
	names := regexp.MustCompile(`FARCAST_AI_[A-Z_]+`)
	set := func(s string) map[string]bool {
		out := map[string]bool{}
		for _, n := range names.FindAllString(s, -1) {
			out[n] = true
		}
		return out
	}
	out, _ := render(t, withAI())
	reads, rendered := set(string(src)), set(out)
	if len(reads) == 0 {
		t.Fatal("the SDK reads no FARCAST_AI_ variable")
	}
	for n := range reads {
		if !rendered[n] {
			t.Errorf("the SDK reads %s, which is not rendered", n)
		}
	}
	for n := range rendered {
		if !reads[n] {
			t.Errorf("%s is rendered, and the SDK does not read it", n)
		}
	}
}

// An app without AI gets nothing of it, also beside one that has it.
func TestAIIsGivenPerApp(t *testing.T) {
	_, docs := render(t, withAI())
	for _, doc := range []struct{ kind, name string }{{"ConfigMap", "web"}, {"Secret", "web-egress"}} {
		for key := range at(t, pick(t, docs, doc.kind, doc.name), "data").(map[string]any) {
			if strings.HasPrefix(key, "FARCAST_AI_") {
				t.Errorf("%s %s has %s", doc.kind, doc.name, key)
			}
		}
	}
	if n := len(at(t, pick(t, docs, "NetworkPolicy", "web"), "spec", "egress").([]any)); n != 3 {
		t.Errorf("web has %d egress rules, want the 3 it had without AI", n)
	}

	rules := at(t, pick(t, docs, "NetworkPolicy", "api"), "spec", "egress").([]any)
	if len(rules) != 4 {
		t.Fatalf("api has %d egress rules, want 4", len(rules))
	}
	const want = "map[ports:[map[port:8443 protocol:TCP]] " +
		"to:[map[namespaceSelector:map[matchLabels:map[kubernetes.io/metadata.name:farcast-system]] " +
		"podSelector:map[matchLabels:map[app.kubernetes.io/name:allthing]]]]]"
	if got := fmt.Sprint(rules[3]); got != want {
		t.Errorf("the AI rule is\n%s\nwant\n%s", got, want)
	}
}

// Without AI the stream is what it was before AI existed, to the byte: every
// deployed application's objects and every plan's digest rest on that.
func TestWithoutAINothingChanges(t *testing.T) {
	plain, _ := render(t, sampleConfig())
	if strings.Contains(plain, "FARCAST_AI") || strings.Contains(plain, "allthing") {
		t.Error("a deployment without AI mentions it")
	}
	c := sampleConfig()
	c.AI, c.AICAPEM, c.AIServerName = map[string]AppAI{}, withAI().AICAPEM, "p42.allthing.farcast"
	if got, _ := render(t, c); got != plain {
		t.Error("an instance with AllThing changed the objects of apps that have no AI")
	}
}

// AI does not lean on storage being wired.
func TestAIWithoutStorage(t *testing.T) {
	c := withAI()
	c.Storage, c.StorageCAPEM = nil, nil
	out, _ := render(t, c)
	if strings.Contains(out, "FARCAST_STORAGE_") || !strings.Contains(out, "FARCAST_AI_CLIENT_KEY") {
		t.Error("AI and storage are not independent")
	}
}

func TestAIThatCannotWorkIsRefused(t *testing.T) {
	leaf := withAI().AI["api"]
	for name, tc := range map[string]struct {
		change func(*Config)
		says   string
	}{
		"no CA":          {func(c *Config) { c.AICAPEM = nil }, "without the instance CA"},
		"no name":        {func(c *Config) { c.AIServerName = "" }, "AllThing's name"},
		"no certificate": {func(c *Config) { c.AI["api"] = AppAI{KeyPEM: leaf.KeyPEM} }, `app "api"`},
		"no key":         {func(c *Config) { c.AI["api"] = AppAI{CertPEM: leaf.CertPEM} }, `app "api"`},
		"an unknown app": {func(c *Config) { c.AI["worker"] = leaf }, `app "worker"`},
	} {
		c := withAI()
		tc.change(&c)
		out, err := Render(c)
		if out != nil || err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error that says %q", name, err, tc.says)
		}
	}
}
