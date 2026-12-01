package gcloudtest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// StateEnv names the state file to a test binary the wrapper starts as
// gcloud. Only the wrapper sets it, so nothing else a block runs sees it.
const StateEnv = "GCLOUDTEST_STATE"

// wrapperArgs are the arguments the wrapper puts before gcloud's: a test
// binary whose TestMain did not call IfInvoked runs no test and starts
// nothing (it prints testing's PASS), rather than running its own tests
// again, each of which could start more.
var wrapperArgs = []string{"-test.run=^$", "--"}

// IfInvoked answers as gcloud, and exits, when the wrapper started this test
// binary as gcloud; otherwise it returns at once. A test binary that uses New
// calls it first in its TestMain:
//
//	func TestMain(m *testing.M) {
//		gcloudtest.IfInvoked()
//		os.Exit(m.Run())
//	}
func IfInvoked() {
	path := os.Getenv(StateEnv)
	if path == "" {
		return
	}
	os.Exit(serve(path, os.Args[1:]))
}

// serve is one invocation: it loads the state, answers, saves the state,
// and gives the exit code. A gcloud line whose standard input is not
// /dev/null would read the block itself, which is the shell's standard
// input; it is not modelled.
func serve(path string, args []string) int {
	if len(args) < len(wrapperArgs) || args[0] != wrapperArgs[0] || args[1] != wrapperArgs[1] {
		_, _ = os.Stderr.WriteString("gcloudtest: started other than by its wrapper " + Marker + "\n")
		return 3
	}
	args = args[len(wrapperArgs):]
	st, err := Load(path)
	if err != nil {
		_, _ = os.Stderr.WriteString("gcloudtest: the state does not load: " + err.Error() + " " + Marker + "\n")
		return 3
	}
	var stdout, stderr string
	code := 0
	if stdinIsDevNull() {
		stdout, stderr, code = st.Exec(args, os.ReadFile)
	} else {
		stdout, stderr, code = st.notModelled(Call{Args: args}, "standard input is not /dev/null")
	}
	if err := st.Save(path); err != nil {
		_, _ = os.Stderr.WriteString("gcloudtest: the state does not save: " + err.Error() + " " + Marker + "\n")
		return 3
	}
	_, _ = os.Stdout.WriteString(stdout)
	_, _ = os.Stderr.WriteString(stderr)
	return code
}

// stdinIsDevNull reports whether standard input is the null device.
func stdinIsDevNull() bool {
	in, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(in, null)
}

// Load reads a state file.
func Load(path string) (State, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, errors.New("the state file is not a state")
	}
	return st, nil
}

// Save writes a state file whole, through a temporary file renamed over it.
func (st State) Save(path string) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// shellQuote is s as one single-quoted POSIX word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
