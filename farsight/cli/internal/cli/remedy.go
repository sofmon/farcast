package cli

import (
	"fmt"
	"strings"
)

// remedied is a failure in a step of connect, kernel deploy, storage deploy
// or reader grant that more than the command itself may run. cause says what
// went wrong and names nothing to run. whole is the same failure as the
// step's own command says it, with what to run next. The error's text is
// cause, so whoever runs the step as one part of more says its own way on,
// and the command itself returns whole (inOwnWords). Kinds and chains are
// whole's, which hold every error cause does.
type remedied struct {
	cause, whole error
}

func (e *remedied) Error() string { return e.cause.Error() }
func (e *remedied) Unwrap() error { return e.whole }

// withRemedy is cause, which the step's own command says with remedy after
// it.
func withRemedy(cause error, remedy string) error {
	return &remedied{cause: cause, whole: fmt.Errorf("%w%s", cause, remedy)}
}

// inOwnWords is err as the step's own command says it: whole for a remedied
// failure, and any other error, nil included, as it is.
func inOwnWords(err error) error {
	if r, ok := err.(*remedied); ok {
		return r.whole
	}
	return err
}

// inBothWords is wrap(err), and for a remedied failure wrap of both its
// texts, so what wrap adds is in the cause and in the whole alike. Wrapping
// one any other way loses its whole text to inOwnWords.
func inBothWords(err error, wrap func(error) error) error {
	if r, ok := err.(*remedied); ok {
		return &remedied{cause: wrap(r.cause), whole: wrap(r.whole)}
	}
	return wrap(err)
}

// withoutPlanAgain is err as a step returns it: a refusal that ends with how
// its own command is run again (msgPlanAgain, msgAskAgain) keeps that end in
// its whole text and not in its cause.
func withoutPlanAgain(err error) error {
	if err == nil {
		return nil
	}
	whole := inOwnWords(err)
	for _, tail := range []string{msgPlanAgain, msgAskAgain} {
		if base, ok := strings.CutSuffix(err.Error(), "; "+tail); ok {
			return &remedied{cause: &writtenError{msg: base, err: err}, whole: whole}
		}
	}
	return err
}
