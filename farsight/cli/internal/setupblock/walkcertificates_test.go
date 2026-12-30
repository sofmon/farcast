//go:build walk

package setupblock

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/devicekey"
	"github.com/sofmon/farcast/farsight/cli/internal/setupblock/gcloudtest"
)

// The two Cloud Shell blocks of the free test of Google's certificate authority
// (ADR 0026, Phases, P3; docs/runbooks/adr-0026-free-certificate-test.md).
//
// The question they help to answer is whether a service account may ask Google
// for the one-time secret that opens an account at the authority. No page of
// Google's shows one that does. So the first block makes a service account with
// the one right that `farcast publish add` gives to the instance's writer, and
// asks as that account, with the same request as planck sends. The second block
// takes everything away again.
//
// They are made of the parts that the product's own blocks are made of, and
// they never leave this file.

// certificateAPIs are what the first block turns on.
var certificateAPIs = []string{"iam.googleapis.com", "iamcredentials.googleapis.com", certificateAPI}

const (
	certificateAPI = "publicca.googleapis.com"

	// certificateSecretsAt is the authority's test side, as planck has it
	// (planck/internal/providers/gke/certaccount.go).
	certificateSecretsAt = "https://preprod-publicca.googleapis.com/v1/projects/"

	// actAsRole lets the human who pastes the block act as the new account. An
	// Owner of the project may give it, and does not have it.
	actAsRole = "roles/iam.serviceAccountTokenCreator"

	// certificateLineTag opens the first block's last line. Behind it stand two
	// one-time secrets, each with its name, and who was given them.
	certificateLineTag = "c1"

	makeSecretsQuestion = "Make one service account for a test, let it ask the certificate authority for one-time secrets, and ask its test side for two?"
	takeAwayQuestion    = "Remove the service account of the certificate test and its right?"
)

// askForSecret is secret, which asks for one one-time secret and leaves the
// answer in $1. $2 is sa for the new account and you for the human. CODE is the
// answer's HTTP status, token where there was not even a credential, and none
// where no answer came. Then $1 is empty, and holds nothing of an earlier try.
//
// The credential reaches curl on its standard input, so that no list of
// processes shows it. gcloud would write it into its own log file too.
const askForSecret = `secret() {
  CODE=token
  : >"$1"
  if [ "$2" = sa ]; then
    CLOUDSDK_CORE_DISABLE_FILE_LOGGING=true gcloud auth print-access-token --impersonate-service-account="$WRITER_SA" --quiet </dev/null >"$TOKEN" 2>/dev/null || return 1
    set -- "$1" 'Accept: application/json'
  else
    CLOUDSDK_CORE_DISABLE_FILE_LOGGING=true gcloud auth print-access-token --quiet </dev/null >"$TOKEN" 2>/dev/null || return 1
    set -- "$1" "X-Goog-User-Project: $PROJECT"
  fi
  CODE="$(printf 'header = "Authorization: Bearer %s"\n' "$(cat "$TOKEN")" | curl -sS --connect-timeout 20 --max-time 60 -K - -X POST -H 'Content-Type: application/json' -H "$2" --data '{}' -o "$1" -w '%{http_code}' "$SECRETS" 2>/dev/null)" || CODE=none
  : >"$TOKEN"
  [ "$CODE" = 200 ]
}`

// readSecret prints the two members of an answer that planck reads.
const readSecret = `import json, sys; a = json.load(open(sys.argv[1])); print(a["keyId"] + ":" + a["b64MacKey"])`

// readRefusal prints which members an answer has, or what kind of refusal it is
// in Google's own fixed words, and never its text.
const readRefusal = `import json, re, sys
a = json.load(open(sys.argv[1]))
e = a.get("error")
w = sorted(a) if e is None else [e.get("status", "")] + [d.get("reason", "") for d in e.get("details", [])]
print(" ".join(x for x in w if re.fullmatch("[A-Za-z0-9_]+", x)))`

// certificateSecrets is the first block.
func certificateSecrets(inst Instance) (Block, error) {
	if err := checkInstance(inst, needProject|needWriter); err != nil {
		return Block{}, err
	}
	s := &script{}
	s.open(Instance{Project: inst.Project, WriterAccount: inst.WriterAccount}, tagSetup, makeSecretsQuestion, "APIS", "TOKEN", "ONE", "TWO")
	// These files hold secrets, and dash runs no EXIT trap after Ctrl-C.
	s.line(`trap 'exit 1' HUP INT TERM`)
	s.enable(certificateAPIs)
	s.createSA(writerAccount, inst)
	s.addGrant(inst, certificateGrant)
	s.line(`YOU="$(gcloud config get-value account --quiet </dev/null 2>/dev/null)" || YOU=''`)
	s.line(`if [ -z "$YOU" ]; then`)
	s.line(`  INCOMPLETE=yes`)
	s.line(`  echo 'your account: not read'`)
	s.line(`elif `, s.retryFor(), ` gcloud iam service-accounts add-iam-policy-binding "$WRITER_SA" --project="$PROJECT" --member="user:$YOU" --role=`, s.q(actAsRole), ` --condition=None --quiet </dev/null >"$OUT" 2>&1; then`)
	s.line(`  echo 'your right to act as the account: added'`)
	s.line(`else`)
	s.line(`  refused 'your right to act as the account'`)
	s.line(`fi`)
	s.line(`if [ "$INCOMPLETE" = yes ]; then`)
	s.line(`  echo 'Stopped: no secret was asked for. Paste the block that cleans up.'`)
	s.line(`  exit 1`)
	s.line(`fi`)

	s.line(`SECRETS="`, certificateSecretsAt, `$PROJECT/locations/global/externalAccountKeys"`)
	s.line(askForSecret)
	s.line(`BEGAN="$(date +%s)" WHO=sa LAST=''`)
	s.line(`echo 'Asking as the service account. New rights need some minutes, so this may wait up to 10 minutes.'`)
	s.line(`until secret "$ONE" sa; do`)
	s.line(`  if [ "$CODE" != "$LAST" ]; then`)
	s.line(`    LAST="$CODE"`)
	s.line(`    echo "  after $(($(date +%s) - BEGAN)) s: not yet ($CODE)"`)
	s.line(`  fi`)
	s.line(`  if [ $(($(date +%s) - BEGAN)) -ge 600 ]; then`)
	s.line(`    WHO=no`)
	s.line(`    break`)
	s.line(`  fi`)
	s.line(`  sleep 10`)
	s.line(`done`)
	s.line(`if [ "$WHO" = sa ]; then`)
	s.line(`  echo "secret: given to the service account after $(($(date +%s) - BEGAN)) s, with $(python3 -I -c '`, readRefusal, `' "$ONE")"`)
	s.line(`else`)
	s.line(`  case "$CODE" in`)
	// Two lines, because a narrow window breaks a long one, and the words at its
	// end say whether it was a refusal of the right.
	s.line(`    401 | 403)`)
	s.line(`      echo "secret: refused to the service account ($CODE)"`)
	s.line(`      echo "secret: the reasons: $(python3 -I -c '`, readRefusal, `' "$ONE" 2>/dev/null || :)" ;;`)
	s.line(`    *) echo "secret: the service account got neither a secret nor a refusal ($CODE), so that question stays open" ;;`)
	s.line(`  esac`)
	s.line(`  if secret "$ONE" you; then`)
	s.line(`    WHO=you`)
	s.line(`    echo 'secret: given to you, so the rest of the test can go on'`)
	s.line(`  else`)
	s.line(`    echo "secret: not given to you either ($CODE) $(python3 -I -c '`, readRefusal, `' "$ONE" 2>/dev/null || :)"`)
	s.line(`    echo 'Stopped. Paste the block that cleans up.'`)
	s.line(`    exit 1`)
	s.line(`  fi`)
	s.line(`fi`)
	s.line(`if ! retry secret "$TWO" "$WHO"; then`)
	s.line(`  echo "second secret: not given ($CODE). Wait some minutes and paste this block again, or paste the block that cleans up."`)
	s.line(`  exit 1`)
	s.line(`fi`)
	s.line(`A="$(python3 -I -c '`, readSecret, `' "$ONE")" && B="$(python3 -I -c '`, readSecret, `' "$TWO")" || {`)
	s.line(`  echo 'The answer does not hold the two values that belong in it. Paste the block that cleans up.'`)
	s.line(`  exit 1`)
	s.line(`}`)
	s.complete("Test setup",
		`echo 'Select everything that this block has printed, with the next line, and copy it. Then type only the word copied in the chat. Paste nothing there: the next line holds two secrets for the test side of the authority.'`,
		`printf '%s:%s:%s:%s\n' `+s.q(certificateLineTag)+` "$A" "$B" "$WHO"`)
	return s.block()
}

// certificateCleanUp is the second block. The services stay turned on: they
// cost nothing, and farcast turns them on itself where it needs them.
func certificateCleanUp(inst Instance) (Block, error) {
	if err := checkInstance(inst, needProject|needWriter); err != nil {
		return Block{}, err
	}
	s := &script{}
	s.open(Instance{Project: inst.Project, WriterAccount: inst.WriterAccount}, tagStep, takeAwayQuestion, teardownTemps...)
	s.iamEnabled(iamOff)
	s.accountReads()
	s.readProjectPolicy()
	s.removeGrant(certificateGrant)
	s.line(`if [ "$INCOMPLETE" = no ]; then`)
	s.indent("  ", func() { s.deleteSA(writerAccount) })
	s.line(`else`)
	s.line(`  echo 'writer account: kept'`)
	s.line(`fi`)
	s.complete("Clean-up")
	return s.block()
}

// TestWalkCertificateBlocks writes the two blocks for one run of the test. It
// prints their names and digests, and nothing of the project.
//
//	FARCAST_WALK=1 FARCAST_WALK_CA_DIR=<directory> FARCAST_WALK_PROJECT=<project ID>
func TestWalkCertificateBlocks(t *testing.T) {
	if os.Getenv("FARCAST_WALK") != "1" {
		t.Skip("a step of the free certificate test; see the runbook")
	}
	dir := os.Getenv("FARCAST_WALK_CA_DIR")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || st.Mode().Perm() != 0o700 || !filepath.IsAbs(dir) {
		t.Fatal("FARCAST_WALK_CA_DIR is not a directory of its own with the mode 0700, or its path is not absolute")
	}
	id, err := devicekey.NewObjectID(devicekey.ServiceAccountID, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	inst := Instance{Project: os.Getenv("FARCAST_WALK_PROJECT"), WriterAccount: id}
	for _, b := range []struct {
		file string
		make func(Instance) (Block, error)
	}{{"begin.sh", certificateSecrets}, {"clean-up.sh", certificateCleanUp}} {
		block, err := b.make(inst)
		if err != nil {
			t.Fatal(err)
		}
		// O_EXCL: a second run would draw another account, and nothing would
		// remove the first one.
		f, err := os.OpenFile(filepath.Join(dir, b.file), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatalf("%s: it is there already, or it cannot be written", b.file)
		}
		_, err = f.WriteString(block.Text)
		if closed := f.Close(); err != nil || closed != nil {
			t.Fatalf("%s: it was not written", b.file)
		}
		fmt.Printf("wrote %s (sha256 %s)\n", b.file, block.SHA256[:12])
	}
}

// ---- Tried without Google ----

// aSecretAnswer is what Google sends, with the escape that its JSON uses for
// the = sign.
const aSecretAnswer = `{
  "name": "projects/1/locations/global/externalAccountKeys/%s",
  "keyId": "%s",
  "b64MacKey": "%s\u003d"
}
`

// withPrograms puts a curl, and a gcloud and a python3 that know two things more,
// in front of the fake's own. The answers of curl come from answers, one after
// the other: a status and the body, and the last one stays.
func withPrograms(t *testing.T, block string, noToken int, answers [][2]string) (text, dir string) {
	t.Helper()
	if _, err := os.Stat("/usr/bin/python3"); err != nil {
		t.Skip("no python3 here")
	}
	dir = t.TempDir()
	for i, a := range answers {
		for name, body := range map[string]string{fmt.Sprintf("status-%d", i+1): a[0], fmt.Sprintf("body-%d", i+1): a[1]} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	next := `n="$(cat '` + dir + `/%[1]s' 2>/dev/null || echo 0)"; n=$((n + 1)); echo "$n" >'` + dir + `/%[1]s'` + "\n"
	pass := "PATH=\"${PATH#*:}\" exec %s \"$@\"\n"
	programs := map[string]string{
		"gcloud": "#!/bin/sh\necho \"$*\" >>'" + dir + "/log-gcloud'\ncase \"$*\" in\n" +
			"'config get-value account --quiet') echo owner@example.com; exit ;;\n" +
			"'auth print-access-token --impersonate-service-account='*) " + fmt.Sprintf(next, "tokens") +
			fmt.Sprintf("  [ \"$n\" -gt %d ] || exit 1\n  echo token-of-the-account; exit ;;\n", noToken) +
			"'auth print-access-token --quiet') echo token-of-the-human; exit ;;\nesac\n" + fmt.Sprintf(pass, "gcloud"),
		"curl": "#!/bin/sh\n" + fmt.Sprintf(next, "asked") +
			"{ echo \"$*\"; cat; } >>'" + dir + "/log-curl'\n" +
			fmt.Sprintf("[ \"$n\" -le %[1]d ] || n=%[1]d\n", len(answers)) +
			"while [ \"$#\" -gt 1 ]; do [ \"$1\" = -o ] && cat '" + dir + "'/body-$n >\"$2\"; shift; done\n" +
			"cat '" + dir + "'/status-$n\n",
		"python3": "#!/bin/sh\ncase \"$3\" in *json.load*) exec /usr/bin/python3 \"$@\" ;; esac\n" + fmt.Sprintf(pass, "python3"),
		// A minute goes by at every look at the clock.
		"date": "#!/bin/sh\n[ \"$*\" = +%s ] || exit 1\n" + fmt.Sprintf(next, "clock") + "echo $((n * 60))\n",
	}
	for name, body := range programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return strings.Replace(block, "\nset -eu\n", "\nset -eu\nPATH='"+dir+"':$PATH\n", 1), dir
}

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheCertificateTestsBlocks(t *testing.T) {
	inst := Instance{Project: "probe-project-1", WriterAccount: testDraw(t, devicekey.ServiceAccountID)}
	begin, err := certificateSecrets(inst)
	if err != nil {
		t.Fatal(err)
	}
	cleanUp, err := certificateCleanUp(inst)
	if err != nil {
		t.Fatal(err)
	}
	one, two := fmt.Sprintf(aSecretAnswer, "k-1", "k-1", "QUJD"), fmt.Sprintf(aSecretAnswer, "k-2", "k-2", "REVG")
	notYet := [2]string{"403", `{"error": {"code": 403, "message": "TEXT-OF-GOOGLE", "status": "PERMISSION_DENIED", "details": [{"reason": "IAM_PERMISSION_DENIED"}]}}`}
	many := slices.Repeat([][2]string{notYet}, 10)

	for _, c := range []struct {
		name    string
		noToken int
		answers [][2]string
		code    int
		last    string
		says    []string
	}{
		{"at once", 0, [][2]string{{"200", one}, {"200", two}}, 0, "c1:k-1:QUJD=:k-2:REVG=:sa",
			[]string{"secret: given to the service account after ", " s, with b64MacKey keyId name\n"}},
		{"after a while", 2, [][2]string{notYet, notYet, {"200", one}, {"200", two}}, 0, "c1:k-1:QUJD=:k-2:REVG=:sa",
			[]string{": not yet (token)\n", ": not yet (403)\n"}},
		{"to the human alone", 0, append(many[:9:9], [2]string{"200", one}, [2]string{"200", two}), 0, "c1:k-1:QUJD=:k-2:REVG=:you",
			[]string{"secret: refused to the service account (403)\nsecret: the reasons: PERMISSION_DENIED IAM_PERMISSION_DENIED\n", "secret: given to you, so the rest"}},
		{"to nobody", 0, many, 1, "Stopped. Paste the block that cleans up.",
			[]string{"secret: not given to you either (403) PERMISSION_DENIED"}},
		// Google was never asked as the account, or its answer was no refusal.
		{"no credential", 99, [][2]string{{"200", one}, {"200", two}}, 0, "c1:k-1:QUJD=:k-2:REVG=:you",
			[]string{"secret: the service account got neither a secret nor a refusal (token), so that question stays open\n"}},
		{"out of order", 0, append(slices.Repeat([][2]string{{"503", ""}}, 9), [2]string{"200", one}, [2]string{"200", two}), 0, "c1:k-1:QUJD=:k-2:REVG=:you",
			[]string{"secret: the service account got neither a secret nor a refusal (503)"}},
		{"one alone", 0, append([][2]string{{"200", one}}, notYet), 1,
			"second secret: not given (403). Wait some minutes and paste this block again, or paste the block that cleans up.", nil},
		{"another answer", 0, [][2]string{{"200", `{"other": "QUJD"}`}}, 1, "The answer does not hold the two values that belong in it. Paste the block that cleans up.", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := baseWorld(t, inst.Project)
			f := gcloudtest.New(t, deletedModes[0].state(before))
			text, dir := withPrograms(t, begin.Text, c.noToken, c.answers)
			res := f.Run(text, "y")
			if res.Code != c.code || lastLine(res.Stdout) != c.last {
				t.Fatalf("exit %d:\n%s%s", res.Code, res.Stdout, res.Stderr)
			}
			for _, want := range c.says {
				if !strings.Contains(res.Stdout, want) {
					t.Errorf("it does not say %q:\n%s", want, res.Stdout)
				}
			}
			for _, bad := range []string{"TEXT-OF-GOOGLE", "token-of"} {
				if strings.Contains(res.Stdout+res.Stderr, bad) {
					t.Errorf("it says %q", bad)
				}
			}
			// What curl was given: the request that planck sends, and the
			// credential on its input alone.
			for line := range strings.Lines(read(t, filepath.Join(dir, "log-curl"))) {
				switch {
				case strings.HasPrefix(line, "header = "):
				case strings.Contains(line, "token-of"):
					t.Errorf("the credential is in curl's arguments")
				case !strings.HasSuffix(line, " https://preprod-publicca.googleapis.com/v1/projects/probe-project-1/locations/global/externalAccountKeys\n"),
					!strings.Contains(line, "-X POST -H Content-Type: application/json"), !strings.Contains(line, "--data {} "):
					t.Errorf("curl was asked %q", line)
				}
			}

			want := before.Clone()
			for _, api := range certificateAPIs {
				if !slices.Contains(want.APIs, api) {
					want.APIs = append(want.APIs, api)
				}
			}
			res = f.Run(cleanUp.Text, "y")
			complete(t, "the clean-up", res, "Clean-up")
			got := f.State().World
			want.NextUID = got.NextUID
			sameWorld(t, "after the clean-up", got, want)
			// A second one finds nothing, and says so.
			res = f.Run(cleanUp.Text, "y")
			complete(t, "the second clean-up", res, "Clean-up")
			sameWorld(t, "after the second clean-up", f.State().World, want)
		})
	}
}

// Nothing happens without a yes, and a refusal by Google stops the first block
// before it asks for a secret.
func TestTheCertificateTestsBlocksRefused(t *testing.T) {
	inst := Instance{Project: "probe-project-1", WriterAccount: testDraw(t, devicekey.ServiceAccountID)}
	begin, err := certificateSecrets(inst)
	if err != nil {
		t.Fatal(err)
	}
	f := gcloudtest.New(t, deletedModes[0].state(baseWorld(t, inst.Project)))
	if res := f.Run(begin.Text, "n"); res.Code != 1 || len(f.State().Log) != 0 {
		t.Errorf("after a no: exit %d, %d calls", res.Code, len(f.State().Log))
	}
	for _, verb := range []string{"projects add-iam-policy-binding", "iam service-accounts add-iam-policy-binding"} {
		st := deletedModes[0].state(baseWorld(t, inst.Project))
		st.Refusals = []gcloudtest.Refusal{{Verb: verb, Message: "PERMISSION_DENIED: no"}}
		f := gcloudtest.New(t, st)
		text, dir := withPrograms(t, begin.Text, 0, [][2]string{{"200", "{}"}})
		res := f.Run(text, "y")
		if _, err := os.Stat(filepath.Join(dir, "log-curl")); res.Code != 1 || err == nil ||
			lastLine(res.Stdout) != "Stopped: no secret was asked for. Paste the block that cleans up." {
			t.Errorf("%s refused: exit %d, asked %v:\n%s", verb, res.Code, err == nil, res.Stdout)
		}
	}
	// Where the service that it reads through never came on, the second block says
	// that there is nothing to remove, and not that something was kept.
	st := deletedModes[0].state(baseWorld(t, inst.Project))
	st.World.APIs = slices.DeleteFunc(st.World.APIs, func(api string) bool { return api == "iam.googleapis.com" })
	cleanUp, err := certificateCleanUp(inst)
	if err != nil {
		t.Fatal(err)
	}
	if res := gcloudtest.New(t, st).Run(cleanUp.Text, "y"); res.Code != 1 || lastLine(res.Stdout) != iamOff {
		t.Errorf("without the service: exit %d:\n%s", res.Code, res.Stdout)
	}
	// The words of the draws never repeat a real name.
	if regexp.MustCompile(`farcast|sofmon`).MatchString(begin.Text) {
		t.Error("the block names FarCast")
	}
}
