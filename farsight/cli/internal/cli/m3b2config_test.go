package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/output"
)

// ADR 0024 M3b.2: config's pending store and identity paths check a name by
// config.ValidateInstanceName, its own copy of the rule 'farcast install'
// names instances by. The two are held equal here, as keeper's is
// (TestKeeperInstanceRuleIsInstallsRule), rather than by making config import
// cli: every name one accepts the other accepts, every name one refuses the
// other refuses, and the longest name is the same. The names are derived, not
// listed, so a range one character wider in either rule is seen: every byte
// value as a whole name, first, in the middle and last, and every length up
// to two past the longest, of letters and of a hyphenated name. Since the
// install walk of 2026-12-21 both refuse a name that begins with farcast-,
// the prefix FarCast puts on the cluster and registry names itself: every
// prefix of farcast- with a name after it, every byte after farcast-, and
// every length after it up to the longest, are derived too.
func TestConfigInstanceRuleIsInstallsRule(t *testing.T) {
	if config.MaxInstanceName != maxInstanceName {
		t.Errorf("config.MaxInstanceName = %d; install allows %d", config.MaxInstanceName, maxInstanceName)
	}
	if config.ReservedInstancePrefix != clusterPrefix {
		t.Errorf("config.ReservedInstancePrefix = %q; install's cluster prefix is %q", config.ReservedInstancePrefix, clusterPrefix)
	}
	names := []string{"", "prod", "farcast-reader-atlas", "a--b", "../x", "a/b", "é", "aé", "a\u200b"}
	for b := range 256 {
		c := string([]byte{byte(b)})
		names = append(names, c, c+"a", "a"+c, "a"+c+"a", "a"+c+"-a", clusterPrefix+c, clusterPrefix+c+"a")
	}
	for n := 1; n <= maxInstanceName+2; n++ {
		names = append(names, strings.Repeat("a", n), "a"+strings.Repeat("-0", n/2)+strings.Repeat("z", n%2))
		if n+len(clusterPrefix) <= maxInstanceName+2 {
			names = append(names, clusterPrefix+strings.Repeat("a", n))
		}
	}
	for i := range len(clusterPrefix) + 1 {
		names = append(names, clusterPrefix[:i], clusterPrefix[:i]+"atlas", "x"+clusterPrefix[:i]+"atlas")
	}
	accepted := 0
	for _, n := range names {
		c, i := config.ValidateInstanceName(n), validateInstanceName(n)
		if (c == nil) != (i == nil) {
			t.Errorf("%q: config.ValidateInstanceName = %v, validateInstanceName = %v", n, c, i)
		}
		if i == nil {
			accepted++
		}
	}
	// A rule that accepted nothing, or everything, would agree with its copy
	// and prove nothing: the derived names hold both.
	if accepted == 0 || accepted == len(names) {
		t.Errorf("install's rule accepts %d of %d derived names", accepted, len(names))
	}
}

// installedBlank rewrites name's credentials.yaml with a blank key, as an
// install with Application Default Credentials wrote it.
func installedBlank(t *testing.T, dir config.Dir, name, key string) {
	t.Helper()
	if err := dir.SaveInstanceCredentials(name, &config.InstanceCredentials{Provider: "gke", ServiceAccountKey: key}); err != nil {
		t.Fatal(err)
	}
}

// ADR 0024 M3b.2 (the fix round's S3): a credentials.yaml that does not
// parse is refused in words that quote no byte of it, loadInstallerKey's
// (and, until ADR 0024 M3b.9 removed it, by the package-level
// ensureRegistry toolchain called): config.LoadInstanceCredentials names
// the file and the fault alone, where the YAML library's text quotes the
// lines around the fault, which hold the installer's private key. Since
// ADR 0024 M3b.10 release reads the key only through loadInstallerKey, at
// its gate or when its writer opens, and its rows are
// TestM3b10bReleaseRefusesAnUnusableKeyAfterTheRetypeWithNothingChanged's
// and TestM3b10bReleaseWithABucketReadsTheKeyBeforeTheRetype's.
func TestCredentialsParseFaultQuotesNoKey(t *testing.T) {
	const secret = "MIIEvSECRETSECRET"
	body := "provider: gke\nservice_account_key: |\n  {\"private_key\": \"-----BEGIN PRIVATE KEY-----\\n" + secret + "\"}\n bad: [\n"
	write := func(t *testing.T, dir config.Dir) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir.InstancePath("prod"), "credentials.yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	quotes := func(err error) bool {
		return err == nil || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "PRIVATE")
	}
	t.Run("loadInstallerKey", func(t *testing.T) {
		_, _, _, dir := newInstallEnv(t, output.ModeHuman)
		recordInstance(t, dir, "prod", "gke")
		write(t, dir)
		if _, err := loadInstallerKey(dir, "prod"); quotes(err) || !strings.Contains(err.Error(), "does not parse (a YAML syntax error at line 4") {
			t.Errorf("loadInstallerKey = %v; want its refusal, by fault and position", err)
		}
	})
}

// ADR 0024 M3b.2: a storage read and a secret read refuse a blank key with
// the kind loadInstallerKey's refusal of it names, credential_missing, in
// the JSON error a script reads; never internal. Since ADR 0024 M3b.11 a
// pure read is the reader's and reads no installer key, so the key is read
// only under --yes, where recordInstance's "prod", which records no reader,
// reads as the writer: its source resolved for real (resolveStorageTokens),
// it is refused in loadInstallerKey's words alone (msgInstallerKeyNone),
// with no "load credentials for" around them, before anything is sent.
func TestBlankKeyRefusalsAreCredentialMissing(t *testing.T) {
	for _, args := range [][]string{{"storage", "ls", "prod:", "--yes"}, {"secret", "ls", "prod", "--yes"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			_, _, _, dir := newInstallEnv(t, output.ModeHuman)
			recordInstance(t, dir, "prod", "gke")
			giveStorage(t, dir, "prod")
			prev := storageTokensDefault
			storageTokensDefault = resolveStorageTokens
			t.Cleanup(func() { storageTokensDefault = prev })
			installedBlank(t, dir, "prod", "")
			var out, errb bytes.Buffer
			full := append([]string{"farcast", "-o", "json", "--config", string(dir)}, args...)
			code := run(context.Background(), full, strings.NewReader(""), &out, &errb)
			var got struct {
				Error struct {
					Message string `json:"message"`
					Code    int    `json:"code"`
					Kind    string `json:"kind"`
				} `json:"error"`
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("%v: stdout is not a JSON error (%v)\nstdout: %s\nstderr: %s", args, err, out.String(), errb.String())
			}
			if want := fmt.Sprintf(msgInstallerKeyNone, "prod"); code != 1 || got.Error.Kind != kindCredentialMissing || got.Error.Message != want ||
				strings.Contains(got.Error.Message, config.ErrNoServiceAccountKey.Error()) {
				t.Errorf("%v = exit %d, %+v; want %q, kind %s", args, code, got.Error, want, kindCredentialMissing)
			}
		})
	}
}
