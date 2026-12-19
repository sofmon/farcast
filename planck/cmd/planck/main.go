// Command planck is a thin manual harness for exercising a Planck provider
// against real cloud credentials — the way to test cluster create/delete
// before the farcast CLI wires Planck into `farcast install` (phase 1.3). It
// is NOT the user-facing CLI (that is `farcast`).
//
// Usage:
//
//	planck <validate|create|status|delete> --provider gke --project P --location REGION [--name NAME] [--credentials key.json] [--node-service-account EMAIL (create; required)]
//
// Without --credentials the harness runs as the machine's Application Default
// Credentials (planck.Config.Ambient), which farcast never does. create
// requires --node-service-account, the account the cluster's nodes run as
// (ADR 0024, D4): without it, create is refused (exit 2) before any file is
// read or any provider opens.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/sofmon/farcast/planck"
	_ "github.com/sofmon/farcast/planck/providers"
)

func main() {
	if err := hardenEnvironment(); err != nil {
		fail("planck: cannot harden the process environment: %v\n", err)
		os.Exit(1)
	}
	os.Exit(run(os.Args))
}

// hardenEnvironment closes the two routes by which vendored Google code starts
// programs nobody asked for (ADR 0023 decision 1): a certificate provider for
// a client certificate, and an executable named by an external-account
// credential. This harness drives real GCP with a service-account key and
// links the same Google libraries as farcast, so it turns both off in its own
// process before anything else runs.
//
// First it unsets what farcast unsets since ADR 0023 M2.3 (design §3.6):
// GOOGLE_SDK_GO_LOGGING_LEVEL, which makes the Google libraries' default
// logger write requests and responses, token bodies among them, to stderr;
// and SSL_CERT_FILE and SSL_CERT_DIR, which replace the system roots Google's
// endpoints, and the key's tokens sent to them, are trusted on (always on
// Linux; on macOS and Windows under GODEBUG=x509sslcertoverrideplatform=1).
// The roots are loaded at their first use, after this. Since ADR 0024 M3b.4 it
// also unsets, as farcast does, GOOGLE_API_CERTIFICATE_CONFIG (a certificate
// configuration file the environment names; GOOGLE_API_USE_CLIENT_CERTIFICATE
// =false is the control), GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB
// (under which the cluster client ignores a token source for Application
// Default Credentials), EXPERIMENTAL_GOOGLE_API_USE_S2A (a metadata server's
// S2A address for the cluster client's TLS) and GOOGLE_CLOUD_QUOTA_PROJECT
// (another project named on every cluster call).
//
// It is a copy of hardenEnvironment in farsight/cli/internal/cli/cli.go, its
// twin: a few calls, which do not earn a package both could import.
func hardenEnvironment() error {
	for _, k := range []string{"GOOGLE_SDK_GO_LOGGING_LEVEL", "SSL_CERT_FILE", "SSL_CERT_DIR", "GOOGLE_API_CERTIFICATE_CONFIG",
		"GOOGLE_API_GO_EXPERIMENTAL_DISABLE_NEW_AUTH_LIB", "EXPERIMENTAL_GOOGLE_API_USE_S2A", "GOOGLE_CLOUD_QUOTA_PROJECT"} {
		if err := os.Unsetenv(k); err != nil {
			return err
		}
	}
	if err := os.Setenv("GOOGLE_API_USE_CLIENT_CERTIFICATE", "false"); err != nil {
		return err
	}
	return os.Unsetenv("GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES")
}

func run(args []string) int {
	if len(args) < 2 {
		usage()
		return 2
	}
	cmd := args[1]

	fs := flag.NewFlagSet("planck "+cmd, flag.ContinueOnError)
	var providerName, project, location, name, creds, nodeAccount string
	fs.StringVar(&providerName, "provider", "gke", "cloud provider")
	fs.StringVar(&project, "project", "", "cloud project / account")
	fs.StringVar(&location, "location", "", "region or zone")
	fs.StringVar(&name, "name", "", "cluster name")
	fs.StringVar(&creds, "credentials", "", "path to a service-account key JSON file (optional; without it, Application Default Credentials)")
	fs.StringVar(&nodeAccount, "node-service-account", "", "email of the account the cluster's nodes run as (create; required)")
	if err := fs.Parse(args[2:]); err != nil {
		return 2
	}
	if cmd == "create" && nodeAccount == "" {
		fail("create needs --node-service-account: the email of the instance's node account\n")
		return 2
	}

	cfg, err := harnessConfig(project, location, creds)
	if err != nil {
		fail("%v\n", err)
		return 1
	}

	p, err := planck.Open(providerName, cfg)
	if err != nil {
		fail("%v\n", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	ref := planck.ClusterRef{Name: name, Location: location}

	switch cmd {
	case "validate":
		if err := p.Validate(ctx); err != nil {
			fail("%v\n", err)
			return 1
		}
		emit("credentials OK\n")
	case "create":
		c, err := p.CreateCluster(ctx, planck.ClusterSpec{Name: name, Location: location, NodeServiceAccount: nodeAccount})
		if err != nil {
			fail("%v\n", err)
			return 1
		}
		emit("cluster %q ready at %s\n", c.Ref.Name, c.Endpoint)
	case "status":
		st, err := p.ClusterStatus(ctx, ref)
		if err != nil {
			fail("%v\n", err)
			return 1
		}
		emit("%s: %s\n", name, st)
	case "delete":
		if err := p.DeleteCluster(ctx, ref); err != nil {
			fail("%v\n", err)
			return 1
		}
		emit("cluster %q deleted\n", name)
	default:
		usage()
		return 2
	}
	return 0
}

// harnessConfig is the harness's Config: the service-account key at creds
// when it is given, and otherwise Ambient, the machine's Application Default
// Credentials (ADR 0024 M3b.4), which the provider refuses to reach unless
// told to.
func harnessConfig(project, location, creds string) (planck.Config, error) {
	cfg := planck.Config{Project: project, Location: location}
	if creds == "" {
		cfg.Ambient = true
		return cfg, nil
	}
	data, err := os.ReadFile(creds)
	if err != nil {
		return planck.Config{}, fmt.Errorf("planck: reading credentials: %w", err)
	}
	cfg.Credentials = data
	return cfg, nil
}

func usage() {
	_, _ = fmt.Fprintln(os.Stderr, "usage: planck <validate|create|status|delete> --provider gke --project P --location REGION [--name NAME] [--credentials key.json] [--node-service-account EMAIL (create; required)]")
}

func emit(format string, a ...any) { _, _ = fmt.Fprintf(os.Stdout, format, a...) }
func fail(format string, a ...any) { _, _ = fmt.Fprintf(os.Stderr, format, a...) }
