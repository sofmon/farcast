package cli

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/farsight/cli/internal/plan"
	"github.com/sofmon/farcast/planck/translate"
)

// accountsDir is an instance with no account key on this machine.
func accountsDir(t *testing.T) config.Dir {
	t.Helper()
	dir := config.Dir(t.TempDir())
	if err := errors.Join(os.Chmod(dir.Path(), 0o700), dir.CreateInstance("atlas")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func accountAt(t *testing.T, name, number string) order.Account {
	t.Helper()
	a, err := authority.ByName(name)
	if err != nil {
		t.Fatal(err)
	}
	key, err := order.NewAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	return order.Account{Address: "https://" + a.Host + "/account/" + number, Key: key}
}

func saveAccount(t *testing.T, dir config.Dir, file string, a order.Account) {
	t.Helper()
	saveKey(t, dir, accountKey{file: file, account: a})
}

// saveOffered is a key whose command was about to write the record.
func saveOffered(t *testing.T, dir config.Dir, file string, a order.Account) {
	t.Helper()
	saveKey(t, dir, accountKey{file: file, account: a, offered: true})
}

func saveKey(t *testing.T, dir config.Dir, key accountKey) {
	t.Helper()
	data, err := key.encode()
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.SavePublicKey("atlas", key.file, data); err != nil {
		t.Fatal(err)
	}
}

func readAccounts(t *testing.T, dir config.Dir, recorded string) accountKeys {
	t.Helper()
	k, err := readAccountKeys(dir, "atlas", recorded)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestAccountKeyFile(t *testing.T) {
	a := accountAt(t, authority.Google, "7")
	const file = config.PublicKeyFile
	for name, k := range map[string]accountKey{
		"with its address": {file, a, false}, "about to be recorded": {file, a, true}, "before it is named": {file, order.Account{Key: a.Key}, false},
	} {
		data, err := k.encode()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		back, err := parseAccountKey(file, data)
		if err != nil || back.account.Address != k.account.Address || !back.account.Key.Equal(a.Key) || back.offered != k.offered || back.file != file {
			t.Errorf("%s: the file came back as %q, offered %v, %v", name, back.account.Address, back.offered, err)
		}
	}

	whole, err := accountKey{account: a}.encode()
	if err != nil {
		t.Fatal(err)
	}
	line, key, _ := bytes.Cut(whole, []byte("\n"))
	for name, bad := range map[string][]byte{
		"empty":                         nil,
		"the address alone":             append(slices.Clone(line), '\n'),
		"an address of no authority":    append([]byte("account: https://acme.example/account/7\n"), key...),
		"one that was about to be":      append([]byte("offered: https://acme.example/account/7\n"), key...),
		"both lines":                    append([]byte("offered: "+a.Address+"\n"), whole...),
		"an empty address":              append([]byte("account: \n"), key...),
		"another line before the key":   append([]byte("note: mine\n"), key...),
		"the address twice":             append(append(slices.Clone(line), '\n'), whole...),
		"something behind the key":      append(slices.Clone(whole), "more\n"...),
		"the key cut short":             whole[:len(whole)-40],
		"an address with a line ending": append([]byte("account: "+a.Address+"\r\n"), key...),
	} {
		if got, err := parseAccountKey(file, bad); err == nil || got.account.Key != nil || got.account.Address != "" {
			t.Errorf("%s: read as %q, %v", name, got.account.Address, err)
		} else if strings.Contains(err.Error(), "PRIVATE") {
			t.Errorf("%s: the error quotes the file: %v", name, err)
		}
	}
	if _, err := (accountKey{account: order.Account{Address: "https://acme.example/account/7", Key: a.Key}}).encode(); err == nil {
		t.Error("an account of no authority was written")
	}
	if _, err := (accountKey{account: order.Account{Address: a.Address}}).encode(); err == nil {
		t.Error("an account without a key was written")
	}
}

// The recorded account's key is found under whichever name a stopped command
// left it, and a key of any other account is never taken for it.
func TestAccountKeysAreHeldAgainstTheRecord(t *testing.T) {
	old, now := accountAt(t, authority.Google, "1"), accountAt(t, authority.Google, "2")
	test := accountAt(t, authority.GoogleStaging, "3")
	newFile := config.NewPublicKeyFile

	t.Run("nothing here", func(t *testing.T) {
		dir := accountsDir(t)
		if k := readAccounts(t, dir, now.Address); k.own != nil || len(k.waiting) != 0 {
			t.Errorf("found %+v", k)
		}
	})
	t.Run("the recorded one", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, now)
		k := readAccounts(t, dir, now.Address)
		if k.own == nil || !k.own.account.Key.Equal(now.Key) || len(k.waiting) != 0 {
			t.Errorf("found %+v", k)
		}
	})
	t.Run("another machine replaced it", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, old)
		if k := readAccounts(t, dir, now.Address); k.own != nil || len(k.waiting) != 0 || len(k.left) != 1 || k.left[0].account.Address != old.Address {
			t.Errorf("the key of another account counts as here, or as gone: %+v", k)
		}
	})
	t.Run("a command stopped after the record", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, old)
		saveAccount(t, dir, newFile(authority.Google), now)
		before := treeOf(t, dir.Path())
		k := readAccounts(t, dir, now.Address)
		if k.own == nil || !k.own.account.Key.Equal(now.Key) || len(k.waiting) != 0 {
			t.Fatalf("found %+v", k)
		}
		if after := treeOf(t, dir.Path()); !maps.Equal(after, before) {
			t.Errorf("reading changed this machine: %v, it was %v", after, before)
		}
		// The old account is still open, and its key alone can close it. So that key
		// gets a name of its own, and nothing waits for the authority.
		for range 2 { // the second time there is nothing to do
			if err := k.settle(dir, "atlas"); err != nil {
				t.Fatal(err)
			}
		}
		if files, err := dir.PublicKeys("atlas"); err != nil || !slices.Equal(files, []string{config.PublicKeyFile, "account.old.1.key"}) {
			t.Errorf("the files are %v, %v", files, err)
		}
		k = readAccounts(t, dir, now.Address)
		if k.own == nil || !k.own.account.Key.Equal(now.Key) || k.unnamed != nil || len(k.left) != 1 || !k.left[0].account.Key.Equal(old.Key) {
			t.Errorf("after it: %+v", k)
		}
		// Whatever the record says later, a replaced account never waits.
		for _, recorded := range []string{"", accountAt(t, authority.Google, "8").Address} {
			for _, key := range readAccounts(t, dir, recorded).waiting {
				if key.account.Address == old.Address {
					t.Errorf("with the record at %q the replaced account waits to be used again", recorded)
				}
			}
		}
	})
	t.Run("a command stopped while it renamed the files", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, now)
		saveAccount(t, dir, newFile(authority.Google), now)
		saveAccount(t, dir, "account.old.1.key", old)
		k := readAccounts(t, dir, now.Address)
		if k.own == nil || k.unnamed != nil || len(k.waiting) != 0 || len(k.left) != 1 {
			t.Fatalf("a copy counts as a key of its own: %+v", k)
		}
		if err := k.settle(dir, "atlas"); err != nil {
			t.Fatal(err)
		}
		if files, err := dir.PublicKeys("atlas"); err != nil || !slices.Equal(files, []string{config.PublicKeyFile, "account.old.1.key"}) {
			t.Errorf("the files are %v, %v", files, err)
		}
	})
	t.Run("another machine put the replaced account back into the record", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, now)
		saveAccount(t, dir, "account.old.1.key", old)
		k := readAccounts(t, dir, old.Address)
		if k.own == nil || k.unnamed != nil || k.settle(dir, "atlas") != nil {
			t.Fatalf("found %+v", k)
		}
		k = readAccounts(t, dir, old.Address)
		if k.own == nil || k.own.file != config.PublicKeyFile || len(k.left) != 1 || k.left[0].account.Address != now.Address {
			t.Errorf("after it: %+v", k)
		}
	})
	t.Run("the instance left the test side", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, now)
		saveOffered(t, dir, newFile(authority.GoogleStaging), test)
		if k := readAccounts(t, dir, now.Address); len(k.waiting) != 0 || len(k.left) != 1 || k.left[0].account.Address != test.Address {
			t.Errorf("nobody closes the account at the test side: %+v", k)
		}
	})
	t.Run("a command stopped after the record, and another machine replaced the account since", func(t *testing.T) {
		dir := accountsDir(t)
		saveOffered(t, dir, newFile(authority.Google), old)
		k := readAccounts(t, dir, now.Address)
		if k.own != nil || len(k.waiting) != 0 || len(k.left) != 1 || k.left[0].account.Address != old.Address {
			t.Fatalf("the account that was replaced waits to be used again: %+v", k)
		}
		if err := k.settle(dir, "atlas"); err != nil {
			t.Fatal(err)
		}
		// Its key stays until the account is closed.
		if k := readAccounts(t, dir, now.Address); len(k.left) != 1 || !k.left[0].account.Key.Equal(old.Key) {
			t.Errorf("after settling: %+v", k)
		}
	})
	t.Run("a record that somebody deleted", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, old)
		saveAccount(t, dir, newFile(authority.Google), now)
		k := readAccounts(t, dir, "")
		if k.own != nil || len(k.left) != 0 || !k.waiting[authority.Google].account.Key.Equal(old.Key) {
			t.Fatalf("the account before does not come back: %+v", k)
		}
		if again, err := k.prepare(dir, "atlas", authority.Google); err != nil || k.offer(dir, "atlas", again) != nil || k.settle(dir, "atlas") != nil {
			t.Fatal(err)
		}
		if k := readAccounts(t, dir, old.Address); k.own == nil || len(k.waiting) != 1 {
			t.Errorf("after the record: %+v", k)
		}
	})
	t.Run("the record was about to be written, and was not", func(t *testing.T) {
		dir := accountsDir(t)
		saveOffered(t, dir, newFile(authority.Google), now)
		if k := readAccounts(t, dir, ""); k.unnamed != nil || len(k.waiting) != 1 || len(k.left) != 0 {
			t.Errorf("the first account: %+v", k)
		}
		saveAccount(t, dir, config.PublicKeyFile, old)
		if k := readAccounts(t, dir, old.Address); k.unnamed != nil || k.own == nil || len(k.waiting) != 1 || len(k.left) != 0 {
			t.Errorf("a new account: %+v", k)
		}
	})
	// Neither key has an account yet, so the addresses are the same.
	t.Run("another command's key under the same name", func(t *testing.T) {
		dir := accountsDir(t)
		k := readAccounts(t, dir, "")
		if _, err := k.prepare(dir, "atlas", authority.Google); err != nil {
			t.Fatal(err)
		}
		theirs := order.Account{Key: old.Key}
		saveAccount(t, dir, newFile(authority.Google), theirs)
		if _, err := k.named(dir, "atlas", authority.Google, now.Address); !errors.Is(err, errAccountKeyMoved) {
			t.Errorf("it ended with %v", err)
		}
		if is := readAccounts(t, dir, "").waiting[authority.Google].account; is.Address != "" || !is.Key.Equal(theirs.Key) {
			t.Errorf("the other command's key is gone, or has the account %q", is.Address)
		}
	})
	t.Run("two commands at the same time", func(t *testing.T) {
		dir := accountsDir(t)
		first, second := readAccounts(t, dir, ""), readAccounts(t, dir, "")
		made, err := first.prepare(dir, "atlas", authority.Google)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := second.prepare(dir, "atlas", authority.Google); !errors.Is(err, errAccountKeyMoved) {
			t.Fatalf("the second one: %v", err)
		}
		second = readAccounts(t, dir, "")
		if again, err := second.prepare(dir, "atlas", authority.Google); err != nil || !again.account.Key.Equal(made.account.Key) {
			t.Errorf("run again, the second one makes a key of its own, %v", err)
		}

		// Both finish the same stopped command. The second one finds it done, and a
		// new key under the same name stays where it is.
		if err := os.Remove(filepath.Join(dir.InstancePath("atlas"), "concourse", newFile(authority.Google))); err != nil {
			t.Fatal(err)
		}
		saveAccount(t, dir, newFile(authority.Google), now)
		first, second = readAccounts(t, dir, now.Address), readAccounts(t, dir, now.Address)
		if err := first.settle(dir, "atlas"); err != nil {
			t.Fatal(err)
		}
		if _, err := first.prepare(dir, "atlas", authority.Google); err != nil {
			t.Fatal(err)
		}
		if err := second.settle(dir, "atlas"); !errors.Is(err, errAccountKeyMoved) {
			t.Errorf("the second one: %v", err)
		}
		if k := readAccounts(t, dir, now.Address); k.own == nil || k.own.file != config.PublicKeyFile || len(k.waiting) != 1 {
			t.Errorf("after both: %+v", k)
		}

		// The second one names the account after the first one was done with it.
		saveAccount(t, dir, newFile(authority.Google), now)
		k := readAccounts(t, dir, now.Address)
		if err := k.settle(dir, "atlas"); err != nil {
			t.Fatal(err)
		}
		if k := readAccounts(t, dir, now.Address); k.own == nil || k.unnamed != nil || len(k.waiting) != 0 {
			t.Errorf("the same key twice: %+v", k)
		}
	})
	t.Run("a command stopped before the record", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, config.PublicKeyFile, old)
		saveAccount(t, dir, newFile(authority.Google), now)
		saveAccount(t, dir, newFile(authority.GoogleStaging), order.Account{Key: test.Key})
		k := readAccounts(t, dir, old.Address)
		if k.own == nil || !k.own.account.Key.Equal(old.Key) || len(k.waiting) != 1 || len(k.left) != 1 {
			t.Fatalf("found %+v", k)
		}
		if err := k.settle(dir, "atlas"); err != nil {
			t.Fatal(err)
		}
		if again := readAccounts(t, dir, old.Address); again.own == nil || len(again.waiting) != 1 || len(again.left) != 1 {
			t.Errorf("settling touched the waiting keys: %+v", again)
		}
	})
	t.Run("a record with no account", func(t *testing.T) {
		dir := accountsDir(t)
		saveAccount(t, dir, newFile(authority.Google), order.Account{Key: now.Key})
		if k := readAccounts(t, dir, ""); k.own != nil || len(k.waiting) != 1 {
			t.Errorf("a key without an address counts as the account of a record without one: %+v", k)
		}
	})
	t.Run("a damaged file", func(t *testing.T) {
		dir := accountsDir(t)
		if err := dir.SavePublicKey("atlas", config.PublicKeyFile, []byte("not a key")); err != nil {
			t.Fatal(err)
		}
		if _, err := readAccountKeys(dir, "atlas", now.Address); err == nil || !strings.Contains(err.Error(), "instances/atlas/concourse/account.key") ||
			!strings.Contains(err.Error(), "move it away and run the command again") {
			t.Errorf("the damaged file: %v", err)
		}
	})
}

// A new account's key is on the disk before anybody uses it, and a command that
// is run again uses the same one.
func TestAccountKeyIsKeptBeforeItIsUsed(t *testing.T) {
	dir := accountsDir(t)
	k := readAccounts(t, dir, "")
	if _, err := k.named(dir, "atlas", authority.Google, accountAt(t, authority.Google, "1").Address); err == nil {
		t.Error("an account was named that has no key here")
	}
	first, err := k.prepare(dir, "atlas", authority.Google)
	if err != nil {
		t.Fatal(err)
	}
	k = readAccounts(t, dir, "") // the command ran again
	again, err := k.prepare(dir, "atlas", authority.Google)
	if err != nil || !again.account.Key.Equal(first.account.Key) {
		t.Fatalf("the second run made another key (%v), so an account that the first one opened is lost", err)
	}
	other, err := k.prepare(dir, "atlas", authority.GoogleStaging)
	if err != nil || other.account.Key.Equal(first.account.Key) {
		t.Errorf("two authorities share a key (%v)", err)
	}

	address := accountAt(t, authority.Google, "1").Address
	if _, err := k.named(dir, "atlas", authority.GoogleStaging, address); err == nil {
		t.Error("the test side's key took an address of the other one")
	}
	if _, err := k.named(dir, "atlas", authority.Google, "https://acme.example/account/1"); err == nil {
		t.Error("an address of no authority was taken")
	}
	named, err := k.named(dir, "atlas", authority.Google, address)
	if err != nil || named.account.Address != address || named.offered {
		t.Fatalf("named = %+v, %v", named.account.Address, err)
	}
	// Until a command is about to record it, nobody else ever had the account.
	another := accountAt(t, authority.Google, "9").Address
	if k := readAccounts(t, dir, another); len(k.waiting) != 1 || k.waiting[authority.Google].account.Address != address {
		t.Errorf("before it was offered: %+v", k)
	}
	if err := k.offer(dir, "atlas", named); err != nil {
		t.Fatal(err)
	}
	if k := readAccounts(t, dir, another); len(k.waiting) != 0 || len(k.left) != 2 || !k.left[1].offered || k.left[1].account.Address != address {
		t.Errorf("after it was offered: %+v", k)
	}
	// Now the record names it.
	if k := readAccounts(t, dir, address); k.own == nil || !k.own.account.Key.Equal(first.account.Key) || len(k.waiting) != 0 {
		t.Errorf("after the record: %+v", k)
	}

	// Where it cannot be saved, no key is given out.
	folder := filepath.Join(dir.InstancePath("atlas"), "concourse")
	if err := errors.Join(os.RemoveAll(folder), os.WriteFile(folder, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	k = accountKeys{waiting: map[string]accountKey{}}
	if made, err := k.prepare(dir, "atlas", authority.Google); err == nil || made.account.Key != nil || len(k.waiting) != 0 {
		t.Errorf("a key that is not on the disk was given out (%v)", err)
	}
}

// Every document that holds a key can be shown in a plan, the same each time.
func TestPlanKeys(t *testing.T) {
	at, err := authority.ByName(authority.Google)
	if err != nil {
		t.Fatal(err)
	}
	render := func() []byte {
		t.Helper()
		k, err := planKeys(at)
		if err != nil {
			t.Fatal(err)
		}
		if k.linePublic == k.doorPublic || bytes.Equal(k.line, k.door) {
			t.Error("the entrance and the door have the same key")
		}
		out := []byte(k.linePublic + "\n" + k.doorPublic + "\n")
		for _, doc := range []func() ([]byte, error){
			func() ([]byte, error) { return deploy.RenderLeaseKeys(k.lease) },
			func() ([]byte, error) { return deploy.RenderLineKey(k.line) },
			func() ([]byte, error) { return deploy.RenderAccount(k.account) },
			func() ([]byte, error) { return translate.RenderDoorKeySecret("web", "site", "farcast-one", k.door) },
		} {
			b, err := doc()
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, b...)
		}
		return out
	}
	if a, b := render(), render(); !bytes.Equal(a, b) {
		t.Error("two plans of the same thing differ")
	}
}

// release names the keys, whichever of the files is there, and they go with the
// rest of the instance's folder.
func TestReleaseErasesTheAccountKeys(t *testing.T) {
	dir := accountsDir(t)
	erased := func() []string {
		t.Helper()
		items, err := releaseErases(dir, "atlas", &config.InstanceMetadata{Name: "atlas"}, releaseStep{})
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	if items := erased(); slices.Contains(items, plan.EraseAccountKeys) {
		t.Errorf("with no key here release erases %v", items)
	}
	saveAccount(t, dir, config.NewPublicKeyFile(authority.Google), accountAt(t, authority.Google, "1"))
	if items := erased(); !slices.Contains(items, plan.EraseAccountKeys) || items[len(items)-1] != plan.EraseInstanceRecord {
		t.Errorf("with a key that waits release erases %v", items)
	}
	if err := dir.RemoveInstanceState("atlas"); err != nil {
		t.Fatal(err)
	}
	if files, err := dir.PublicKeys("atlas"); err != nil || len(files) != 0 {
		t.Errorf("after a release the keys are still here: %v, %v", files, err)
	}
}
