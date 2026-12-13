package signal

import "context"

type SecretKind string

const (
	SecretCaptcha SecretKind = "captcha"
	SecretCode    SecretKind = "code"
	SecretPIN     SecretKind = "pin"
)

const (
	ActionCodeRequested        = "code_requested"
	ActionCaptchaRequired      = "captcha_required"
	ActionCodeRequired         = "code_required"
	ActionVerified             = "verified"
	ActionLockRequired         = "lock_required"
	ActionUncertain            = "uncertain"
	ActionPublished            = "published"
	ActionReady                = "ready"
	ActionRetryLater           = "retry_later"
	ActionRegistrationRequired = "registration_required"
	ActionUnsupported          = "unsupported"
)

type RegistrationRequest struct {
	DataDir, Number string
	Voice, Resend   bool
	Read            func(context.Context, SecretKind) ([]byte, error)
}

type RegistrationResult struct {
	Action, Next             string
	RetryAfter, AttemptsLeft *int
	Account                  *Account
}
