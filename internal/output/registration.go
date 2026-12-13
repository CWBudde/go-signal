package output

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/google/uuid"
)

type registrationJSON struct {
	Action       string       `json:"action"`
	Next         string       `json:"next,omitempty"`
	RetryAfter   *int         `json:"retryAfter,omitempty"`
	AttemptsLeft *int         `json:"attemptsLeft,omitempty"`
	Account      *AccountJSON `json:"account,omitempty"`
}

const numberExpr = `\+[1-9][0-9]{1,14}`

var (
	errRegistrationResult = errors.New("invalid registration result")
	registrationNumber    = regexp.MustCompile("^" + numberExpr + "$")
	registrationNext      = regexp.MustCompile(`^(account show( -a ` + numberExpr + `)?|verify ` + numberExpr +
		`|register ` + numberExpr + `( --voice)?( --resend)?)$`)
)

// Registration prints only public actions, follow-up commands and primary identifiers.
func (p *Printer) Registration(result signal.RegistrationResult) error {
	switch result.Action {
	case signal.ActionCodeRequested, signal.ActionCaptchaRequired, signal.ActionCodeRequired, signal.ActionVerified,
		signal.ActionLockRequired, signal.ActionUncertain, signal.ActionPublished, signal.ActionReady,
		signal.ActionRetryLater, signal.ActionRegistrationRequired, signal.ActionUnsupported:
	default:
		return errRegistrationResult
	}

	if result.Next != "" && !registrationNext.MatchString(result.Next) {
		return errRegistrationResult
	}

	data := registrationJSON{
		Action: result.Action, Next: result.Next,
		RetryAfter: result.RetryAfter, AttemptsLeft: result.AttemptsLeft,
	}
	if account := result.Account; account != nil {
		if !registrationNumber.MatchString(account.Number) ||
			uuid.Validate(account.ACI) != nil || uuid.Validate(account.PNI) != nil {
			return errRegistrationResult
		}

		data.Account = &AccountJSON{Number: account.Number, ACI: account.ACI, PNI: account.PNI, DeviceID: account.DeviceID}
	}

	if p.format == JSON {
		return p.writeJSON(struct {
			Version      int              `json:"version"`
			Registration registrationJSON `json:"registration"`
		}{SchemaVersion, data})
	}

	return p.registrationPlain(data)
}

func (p *Printer) registrationPlain(data registrationJSON) error {
	var text strings.Builder
	fmt.Fprintf(&text, "Registration: %s\n", data.Action)

	if acc := data.Account; acc != nil {
		fmt.Fprintf(&text, "Number: %s\nACI: %s\nPNI: %s\nDevice ID: %d\n", acc.Number, acc.ACI, acc.PNI, acc.DeviceID)
	}

	if data.RetryAfter != nil {
		fmt.Fprintf(&text, "Retry after: %d s\n", *data.RetryAfter)
	}

	if data.AttemptsLeft != nil {
		fmt.Fprintf(&text, "PIN attempts left: %d\n", *data.AttemptsLeft)
	}

	if data.Next != "" {
		fmt.Fprintf(&text, "Next: go-signal %s\n", data.Next)
	}

	_, err := fmt.Fprint(p.w, text.String())
	if err != nil {
		return fmt.Errorf("write registration: %w", err)
	}

	return nil
}
