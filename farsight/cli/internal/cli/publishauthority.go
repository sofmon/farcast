package cli

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"time"

	"github.com/sofmon/farcast/concourse/authority"
	"github.com/sofmon/farcast/concourse/certstatus"
	"github.com/sofmon/farcast/concourse/order"
	"github.com/sofmon/farcast/concourse/routes"
	"github.com/sofmon/farcast/farsight/cli/internal/config"
	"github.com/sofmon/farcast/planck"
)

// certificateAuthority is what farcast itself asks a certificate authority. The
// certificates are the renewer's work.
type certificateAuthority interface {
	Terms(ctx context.Context) (string, error)
	Open(ctx context.Context, agreed, name string, secret []byte) (account string, err error)
	Close(ctx context.Context) error
}

// certificateAuthorityDefault reaches the authority itself. A variable, so no
// test of the package does.
var certificateAuthorityDefault = func(a authority.Authority, account string, key crypto.Signer) certificateAuthority {
	return order.New(a, account, key, order.Way{})
}

// accountWork is what a command needs to open or close an account at a
// certificate authority.
type accountWork struct {
	authorityAt  func(a authority.Authority, account string, key crypto.Signer) certificateAuthority // default: certificateAuthorityDefault
	openProvider providerOpener                                                                      // default: openProviderDefault
	now          func() time.Time
	sleep        func(context.Context, time.Duration) error
}

const (
	// authorityWait is how long one answer of the authority may take.
	authorityWait = time.Minute
	// roleWait is how long the cloud may refuse the writer a one-time secret
	// after the block gave it the right. Google says that such a change needs
	// minutes. roleLeast is how long the command asks in any case, and rolePoll
	// how often.
	roleWait  = 10 * time.Minute
	roleLeast = 2 * time.Minute
	rolePoll  = 15 * time.Second

	msgAuthorityTerms  = "read the agreement of the certificate authority %s: %w"
	msgAuthorityOpen   = "open an account at the certificate authority %s: %w. Its key is saved on this machine, and the same command uses it again"
	msgAuthorityWaits  = "waiting until the project lets farcast ask for the account at the certificate authority. The block gave that right a moment ago (up to %d minutes)"
	msgAuthorityNoRole = "the project does not let farcast's writer ask for an account at the certificate authority yet: %w. " +
		"Google may need some more minutes, so run the same command again. If that does not help, a project Owner has to give %s again"
	msgAuthorityStray = "This machine still has the key of an account that the instance does not use any more: %s. At the end that account is closed, and then its key is removed here."
	msgAuthorityLeft  = "the account %s, which the instance does not use any more, may still be open: %w. Its key stays on this machine, " +
		"and the next 'farcast publish add' or 'farcast publish rekey --account' tries to close it again"
	msgAuthorityUnseen = "nobody looked for accounts that the instance does not use any more: %w"
	msgAuthorityNoName = "an earlier command began to open an account at the certificate authority %s, and the answer never came. The instance does not need it. " +
		"It may be there all the same, and farcast cannot close it, because it does not know its address"
	msgAuthorityGone  = "the certificate authority did not close the account %s: %w. It may be closed already"
	msgAuthorityStays = "the certificate authority did not close the account %s: %w. It may still be open, and farcast cannot close it any more"
	msgAuthorityNone  = "this instance's cloud gives nobody an account at a certificate authority of its own"
)

// terms is the link to the agreement that the operator accepts with a new
// account, "" when the authority has none.
func (w accountWork) terms(ctx context.Context, a authority.Authority) (string, error) {
	ctx, stop := context.WithTimeout(ctx, authorityWait)
	defer stop()
	link, err := w.authorityAt(a, "", nil).Terms(ctx)
	if err != nil {
		return "", fmt.Errorf(msgAuthorityTerms, a.Name, authorityError(err))
	}
	return link, nil
}

// authorityError says what a certificate authority answered in the operator's
// words. order gives a word from a closed list and nothing that came from
// outside.
func authorityError(err error) error {
	text := "it answered in a way that farcast does not know"
	switch order.Problem(err) {
	case certstatus.NoWay:
		text = "this machine cannot reach it"
	case certstatus.TooSlow:
		text = "it did not answer in time"
	case certstatus.Account, certstatus.Refused:
		text = "it refused the account"
	case certstatus.Agreement:
		text = "it has another agreement than the one that was shown"
	case certstatus.TooMany:
		text = "it says that there were too many requests, so try again later"
	}
	return &writtenError{msg: text, err: err}
}

// open gives an account at an authority that the route record does not name yet.
// Its key is saved here before anybody uses it, and its address as soon as the
// authority has named it. So a stopped command leaves no account that nobody can
// close, and the next one takes it. agreement is the link that the operator said
// yes to.
func (w accountWork) open(ctx context.Context, env *Env, meta *config.InstanceMetadata, keys *accountKeys, a authority.Authority, agreement string, consent roleConsent) (accountKey, error) {
	key, err := keys.prepare(env.ConfigDir, meta.Name, a.Name)
	if err != nil || key.account.Address != "" {
		return key, err
	}
	secret, err := w.secret(ctx, env, meta, a, consent)
	if err != nil {
		return accountKey{}, err
	}
	short, stop := context.WithTimeout(ctx, authorityWait)
	defer stop()
	address, err := w.authorityAt(a, "", key.account.Key).Open(short, agreement, secret.Name, secret.Key())
	if err != nil {
		return accountKey{}, fmt.Errorf(msgAuthorityOpen, a.Name, authorityError(err))
	}
	return keys.named(env.ConfigDir, meta.Name, a.Name, address)
}

// closeOthers closes every account whose key is here and that the instance does
// not use any more. It comes last in a command and never fails: the instance does
// not need it, and the CAA records keep such an account out. The result is what
// became of each one, by its address: oldClosed, oldRefused or oldSilent.
//
// The command may have waited for minutes, and another one may have replaced the
// account since. Then what looks left here may be the instance's new account. So
// the files are read first and the route record after them: a key gets its lasting
// name only once the record names its account. If the record names another account
// than the command's own, everything is left to the next command.
func (w accountWork) closeOthers(ctx context.Context, env *Env, work *closing) map[string]string {
	became := map[string]string{}
	meta, recorded := work.meta, work.record.ACMEAccount
	keys, err := readAccountKeys(env.ConfigDir, meta.Name, recorded)
	if err == nil && len(keys.left) == 0 {
		return became
	}
	var now *routes.Document
	if err == nil {
		now, _, err = readRoutes(ctx, work.cl)
	}
	if err != nil {
		fprintln(env.Err, fmt.Errorf(msgAuthorityUnseen, err))
		return became
	}
	if now.ACMEAccount != recorded {
		return became
	}
	for _, left := range keys.left {
		what, err := w.closeLeft(ctx, env, meta, left)
		if err != nil {
			fprintln(env.Err, err)
		}
		if left.account.Address != "" {
			became[left.account.Address] = what
		}
	}
	return became
}

// closeLeft closes one of them with its own key, and then removes that key. A no
// of the authority ends that too, because an account that somebody has closed
// already gets one. Without an answer the key stays.
func (w accountWork) closeLeft(ctx context.Context, env *Env, meta *config.InstanceMetadata, key accountKey) (became string, said error) {
	became = oldClosed
	if account := key.account; account.Address != "" {
		a, err := authority.ByAccount(account.Address)
		if err != nil {
			return oldSilent, err
		}
		short, stop := context.WithTimeout(ctx, authorityWait)
		defer stop()
		if err = w.authorityAt(a, account.Address, account.Key).Close(short); err != nil {
			became = oldRefused
			switch order.Problem(err) {
			case certstatus.NoWay, certstatus.TooSlow, certstatus.TooMany:
				return oldSilent, fmt.Errorf(msgAuthorityLeft, account.Address, authorityError(err))
			case certstatus.Account, certstatus.Refused:
				said = fmt.Errorf(msgAuthorityGone, account.Address, authorityError(err))
			default:
				said = fmt.Errorf(msgAuthorityStays, account.Address, authorityError(err))
			}
		}
	} else if of, known := config.AuthorityOfNewKey(key.file); known {
		said = fmt.Errorf(msgAuthorityNoName, of)
	}
	switch err := key.unchanged(env.ConfigDir, meta.Name); {
	case errors.Is(err, errAccountKeyMoved): // another command has done the same
		return became, said
	case err != nil:
		return became, errors.Join(said, err)
	}
	return became, errors.Join(said, env.ConfigDir.DropPublicKey(meta.Name, key.file))
}

// secret asks the cloud for the one-time secret that opens an account. The
// role for it is new, so a refusal is asked again for a while.
func (w accountWork) secret(ctx context.Context, env *Env, meta *config.InstanceMetadata, a authority.Authority, consent roleConsent) (planck.CertificateAccountSecret, error) {
	var none planck.CertificateAccountSecret
	src, err := writerSource(env.ConfigDir, meta, consent)
	if err != nil {
		return none, err
	}
	provider, err := w.openProvider(meta, src)
	if err != nil {
		return none, err
	}
	accounts, ok := provider.(planck.CertificateAccounts)
	if !ok {
		return none, errors.New(msgAuthorityNone)
	}
	now := w.now()
	end := now.Add(roleLeast)
	if shown, any := meta.Public.LastShown(); any && shown.ShownAt.Add(roleWait).After(end) {
		end = shown.ShownAt.Add(roleWait)
	}
	for said := false; ; said = true {
		secret, err := accounts.NewCertificateAccountSecret(ctx, a.Name == authority.GoogleStaging)
		switch {
		case err == nil:
			return secret, nil
		case !errors.Is(err, planck.ErrCertificateAccountRefused):
			return none, fmt.Errorf("ask for the one-time secret that opens an account at the certificate authority: %w", err)
		case !w.now().Add(rolePoll).Before(end):
			return none, withKind(kindForbidden, fmt.Errorf(msgAuthorityNoRole, err, certificateRight(meta)))
		}
		if !said {
			fprintf(env.Err, msgAuthorityWaits+"\n", int((end.Sub(now)+time.Minute-1)/time.Minute))
		}
		if err := w.sleep(ctx, rolePoll); err != nil {
			return none, err
		}
	}
}
