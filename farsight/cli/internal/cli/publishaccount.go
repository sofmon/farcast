package cli

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/deploy"
	"github.com/sofmon/farcast/concourse/doorrules"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/fatline/policy"
)

// The keys of the instance's account at the certificate authority, on this
// machine (ADR 0026 decision 7), and the fixed keys that a plan is rendered
// with.

// accountKey is one key file: the account that the key opens, and its address
// once that is known.
type accountKey struct {
	file    string
	account order.Account
	// offered says that a command was about to write the account into the route
	// record. So the instance may have had it.
	offered bool
}

// The first line of a key file holds the account's address. It is there from the
// moment the authority has named it, and begins with offeredLine once a command
// was about to record it. So the key and all that is known of it are one file,
// and a stopped command cannot part them.
const (
	accountLine = "account: "
	offeredLine = "offered: "
)

func (k accountKey) encode() ([]byte, error) {
	key, err := order.EncodeAccountKey(k.account.Key)
	if err != nil || k.account.Address == "" {
		return key, err
	}
	if _, err := authority.ByAccount(k.account.Address); err != nil {
		return nil, err
	}
	line := accountLine
	if k.offered {
		line = offeredLine
	}
	return append([]byte(line+k.account.Address+"\n"), key...), nil
}

func parseAccountKey(name string, file []byte) (accountKey, error) {
	k := accountKey{file: name}
	rest, named := bytes.CutPrefix(file, []byte(accountLine))
	if !named {
		rest, k.offered = bytes.CutPrefix(file, []byte(offeredLine))
	}
	if named || k.offered {
		address, key, _ := bytes.Cut(rest, []byte("\n"))
		if _, err := authority.ByAccount(string(address)); err != nil {
			return accountKey{}, err
		}
		k.account.Address, file = string(address), key
	}
	var err error
	if k.account.Key, err = order.ParseAccountKey(file); err != nil {
		return accountKey{}, err
	}
	return k, nil
}

// accountKeys are the key files of an instance on this machine, held against the
// account that the route record names.
type accountKeys struct {
	// own is the key of exactly that account, nil when this machine has none. A
	// key of any other account counts as not here: it is never put into the
	// cluster, and never used to close or to revoke.
	own *accountKey
	// waiting are the keys of accounts that no record ever named, by the
	// authority they were made for.
	waiting map[string]accountKey
	// left are the keys of accounts that the instance had, or may have had, and
	// that its record does not name any more. None of them may come back, because
	// a key that was replaced may be known to somebody. Such an account is closed
	// before its key goes (accountWork.closeOthers).
	left []accountKey
	// unnamed is own, when its file still has its first name. A command was
	// stopped then before the certificate renewer had the key for certain.
	unnamed *accountKey
	// copies are own's key in files with a second name, which a command left that
	// was stopped while it renamed the file, or that ran beside another one.
	copies []accountKey
}

// readAccountKeys reads them and changes nothing. recorded is the route
// record's account, "" for none.
//
// The record says first what a key is, and only then the file's name. A command
// that was stopped after it wrote the record has not given the new key its
// lasting name yet, and accountKeys.settle finishes that.
//
// A command can also be stopped, or overtaken, just before it writes the record.
// While the record names an account whose key is here, or none, that write never
// happened, and the next command goes on with the new key, which only this
// machine has. When the record names an account whose key is not here, another
// machine made that one, and nobody can say what it replaced.
func readAccountKeys(dir config.Dir, name, recorded string) (accountKeys, error) {
	k := accountKeys{waiting: map[string]accountKey{}}
	var offered []accountKey
	files, err := dir.PublicKeys(name)
	if err != nil {
		return accountKeys{}, err
	}
	for _, file := range files {
		data, found, err := dir.LoadPublicKey(name, file)
		if err != nil {
			return accountKeys{}, err
		}
		if !found {
			continue
		}
		key, err := parseAccountKey(file, data)
		if err != nil {
			return accountKeys{}, fmt.Errorf(msgAccountKeyFile, name, file, err)
		}
		of, waits := config.AuthorityOfNewKey(file)
		switch {
		case key.account.Address != "" && key.account.Address == recorded:
			if k.own != nil {
				k.copies = append(k.copies, key)
				continue
			}
			k.own = &key
			if waits {
				k.unnamed = &key
			}
		case file == config.PublicKeyFile && recorded == "":
			// Somebody deleted the record. Nobody has replaced this account, so the
			// instance goes on with it.
			if a, err := authority.ByAccount(key.account.Address); err == nil {
				k.waiting[a.Name] = key
			}
		case !waits:
			k.left = append(k.left, key)
		case of == authority.GoogleStaging && recorded != "" && !atStaging(recorded):
			// The instance has the real authority now, and there is no way back from
			// it. So nobody uses this account any more.
			k.left = append(k.left, key)
		case key.offered && recorded != "":
			offered = append(offered, key)
		default:
			k.wait(of, key)
		}
	}
	for _, key := range offered {
		if of, _ := config.AuthorityOfNewKey(key.file); k.own != nil {
			k.wait(of, key)
		} else {
			k.left = append(k.left, key)
		}
	}
	return k, nil
}

func atStaging(account string) bool {
	a, err := authority.ByAccount(account)
	return err == nil && a.Name == authority.GoogleStaging
}

// wait is for the first key that waits at an authority. Any other stays in its
// file until that one has its lasting name.
func (k accountKeys) wait(authorityName string, key accountKey) {
	if _, taken := k.waiting[authorityName]; !taken {
		k.waiting[authorityName] = key
	}
}

// unchanged says whether the file still holds this key. Two commands can work
// with these files at the same time.
func (k accountKey) unchanged(dir config.Dir, name string) error {
	data, found, err := dir.LoadPublicKey(name, k.file)
	if err != nil {
		return err
	}
	if now, err := parseAccountKey(k.file, data); !found || err != nil || now.account.Address != k.account.Address || !now.account.Key.Equal(k.account.Key) {
		return errAccountKeyMoved
	}
	return nil
}

// msgAccountKeyFile is a key file that farcast cannot use. Only somebody else can
// have damaged it, because farcast writes it whole or not at all.
const msgAccountKeyFile = "instances/%s/concourse/%s on this machine: %w. If you cannot repair the file, move it away and run the command again. " +
	"The account in it can then not be closed any more, unless another machine has its key"

// settle gives the key of the recorded account its lasting name. The key before
// it gets a name of its own, so that its account can be closed whenever its
// authority answers. `rm`, `budget` and a plain `rekey` do not read these files,
// so a damaged one never keeps a site open.
func (k *accountKeys) settle(dir config.Dir, name string) error {
	if err := k.dropCopies(dir, name); err != nil {
		return err
	}
	if k.own == nil || k.own.file == config.PublicKeyFile {
		return nil
	}
	if err := k.own.unchanged(dir, name); err != nil {
		return err
	}
	if err := k.retire(dir, name, config.PublicKeyFile); err != nil {
		return err
	}
	switch err := dir.KeepPublicKey(name, k.own.file); {
	case errors.Is(err, fs.ErrExist):
		return errAccountKeyMoved
	case err != nil:
		return err
	}
	k.own.file, k.unnamed = config.PublicKeyFile, nil
	return nil
}

// dropCopies removes the files that hold own's key a second time.
func (k *accountKeys) dropCopies(dir config.Dir, name string) error {
	for _, c := range k.copies {
		if err := c.unchanged(dir, name); err != nil {
			return err
		}
		if err := dir.DropPublicKey(name, c.file); err != nil {
			return err
		}
	}
	k.copies = nil
	return nil
}

// retire gives a key whose account is still to be closed another name, when its
// file has the one that another key needs.
func (k *accountKeys) retire(dir config.Dir, name, file string) error {
	for i := range k.left {
		if k.left[i].file != file {
			continue
		}
		now, err := dir.RetirePublicKey(name, file)
		if err != nil {
			return err
		}
		k.left[i].file = now
	}
	return nil
}

// errAccountKeyMoved is two commands that work with these files at the same
// time. The second one stops, and finds the first one's key when it is run
// again.
var errAccountKeyMoved = errors.New("another command on this machine has changed the key of the instance's account at the certificate authority. Run this one again")

// prepare gives the key for a new account at an authority: the one that waits
// from a stopped command, or a new one, which is saved before anybody uses it.
func (k *accountKeys) prepare(dir config.Dir, name, authorityName string) (accountKey, error) {
	if waiting, ok := k.waiting[authorityName]; ok {
		return waiting, nil
	}
	key, err := order.NewAccountKey()
	if err != nil {
		return accountKey{}, err
	}
	made := accountKey{file: config.NewPublicKeyFile(authorityName), account: order.Account{Key: key}}
	// Either may have the file's name.
	if err := errors.Join(k.dropCopies(dir, name), k.retire(dir, name, made.file)); err != nil {
		return accountKey{}, err
	}
	switch err := k.save(name, authorityName, made, dir.CreatePublicKey); {
	case errors.Is(err, fs.ErrExist):
		return accountKey{}, errAccountKeyMoved
	case err != nil:
		return accountKey{}, err
	}
	return made, nil
}

// named notes the address that the authority gave the account, in its file.
func (k *accountKeys) named(dir config.Dir, name, authorityName, address string) (accountKey, error) {
	key, ok := k.waiting[authorityName]
	if !ok {
		return accountKey{}, errors.New("farcast has no key for the account that it opened")
	}
	if a, err := authority.ByAccount(address); err != nil {
		return accountKey{}, err
	} else if a.Name != authorityName {
		return accountKey{}, fmt.Errorf("the certificate authority %s named an account of %s", authorityName, a.Name)
	}
	// Another command may have finished with this key while the authority was
	// asked. Its file must not come back.
	if err := key.unchanged(dir, name); err != nil {
		return accountKey{}, err
	}
	key.account.Address = address
	return key, k.save(name, authorityName, key, dir.SavePublicKey)
}

// offer notes in the key's file that the route record is about to name the
// account.
func (k *accountKeys) offer(dir config.Dir, name string, key accountKey) error {
	of, waits := config.AuthorityOfNewKey(key.file)
	if key.offered || !waits {
		return nil
	}
	if err := key.unchanged(dir, name); err != nil {
		return err
	}
	key.offered = true
	return k.save(name, of, key, dir.SavePublicKey)
}

func (k *accountKeys) save(name, authorityName string, key accountKey, write func(name, file string, data []byte) error) error {
	data, err := key.encode()
	if err != nil {
		return err
	}
	if err := write(name, key.file, data); err != nil {
		return err
	}
	k.waiting[authorityName] = key
	return nil
}

// leaves are the accounts that nobody uses any more once the instance has one at
// this authority: those that are left, the one of a record that somebody
// deleted, and one at the test side when the instance goes to the real one.
func (k accountKeys) leaves(to string) []accountKey {
	out := slices.Clone(k.left)
	for of, key := range k.waiting {
		if of != to && (key.file == config.PublicKeyFile || of == authority.GoogleStaging) {
			out = append(out, key)
		}
	}
	return out
}

// strays are the sentences about the accounts that are closed on the way.
func (k accountKeys) strays(authorityName string) (out []string) {
	for _, key := range k.leaves(authorityName) {
		if key.account.Address != "" {
			out = append(out, fmt.Sprintf(msgAuthorityStray, key.account.Address))
		}
	}
	return out
}

// ---------------------------------------------------------------- the keys of a command

// publishKeys is every key that a first `publish add` makes. The private halves
// go into Secrets, and the public ones into the route record and the door's
// rules.
type publishKeys struct {
	line, door             []byte // the counting line's private halves: the entrance's, and the app's door's
	linePublic, doorPublic string
	account                order.Account
	lease                  deploy.LeaseKeys
}

// madeKeys are the keys that a command makes after the yes, all but the
// account's.
func madeKeys() (k publishKeys, err error) {
	var err1, err2, err3 error
	k.line, k.linePublic, err1 = doorrules.NewKey()
	k.door, k.doorPublic, err2 = doorrules.NewKey()
	k.lease, err3 = deploy.NewLeaseKeys()
	return k, errors.Join(err1, err2, err3)
}

// madeCredential is the certificate renewer's credential for FatLine.
var madeCredential = policy.NewCredential

// placeholderAccount stands in a plan for the account's address, which nobody
// knows before the account is open.
const placeholderAccount = "<account>"

// planKeys are the keys that a plan is rendered with. No key is made before the
// yes, and a plan must be the same each time. So these are fixed, everybody can
// work them out, and none of them ever reaches a cluster: the command renders
// everything again with the keys it made.
//
// at is the authority whose first account a plan pretends to have. An address
// has to name one of its hosts to be written into the record at all.
func planKeys(at authority.Authority) (publishKeys, error) {
	var k publishKeys
	fixed := func(n byte) *ecdsa.PrivateKey {
		scalar := make([]byte, 32)
		scalar[31] = n
		key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar)
		if err != nil {
			panic("cli: a fixed key for plans is not one: " + err.Error()) // a constant's own mistake
		}
		return key
	}
	var err1, err2 error
	k.line, k.linePublic, err1 = doorrules.EncodeKey(fixed(1))
	k.door, k.doorPublic, err2 = doorrules.EncodeKey(fixed(2))
	pair := func(part string) deploy.KeyPair {
		return deploy.KeyPair{Certificate: []byte("farcast-placeholder:lease:" + part + ":cert"), Key: []byte("farcast-placeholder:lease:" + part + ":key")}
	}
	k.account = order.Account{Address: "https://" + at.Host + "/account/1", Key: fixed(3)}
	k.lease = deploy.LeaseKeys{TechnoCore: pair("technocore"), Entrance: pair("entrance"), Meter: pair("meter")}
	return k, errors.Join(err1, err2)
}
