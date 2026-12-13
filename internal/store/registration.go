package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"
)

var (
	ErrRegistrationBusy        = errors.New("registration already in progress")
	ErrRegistrationState       = errors.New("invalid registration state")
	ErrRegistrationUnsupported = errors.New("registration unsupported on this build")
)

type (
	RegistrationPhase     string
	RegistrationOperation string
	RegistrationRejection string
)

const (
	PhaseStarting  RegistrationPhase = "starting"
	PhaseSession   RegistrationPhase = "session"
	PhaseVerified  RegistrationPhase = "verified"
	PhaseLocked    RegistrationPhase = "locked"
	PhaseRecovered RegistrationPhase = "recovered"
	PhaseRejected  RegistrationPhase = "rejected"
	PhaseAccepted  RegistrationPhase = "accepted"
	PhasePublished RegistrationPhase = "published"
	PhaseReady     RegistrationPhase = "ready"

	OpNone    RegistrationOperation = ""
	OpStart   RegistrationOperation = "start"
	OpCaptcha RegistrationOperation = "captcha"
	OpSMS     RegistrationOperation = "sms"
	OpVoice   RegistrationOperation = "voice"
	OpVerify  RegistrationOperation = "verify"
	OpCreate  RegistrationOperation = "create"
	OpRestore RegistrationOperation = "restore"
	OpSetup   RegistrationOperation = "setup"

	RejectDenied      RegistrationRejection = "denied"
	RejectTransfer    RegistrationRejection = "transfer"
	RejectExpired     RegistrationRejection = "expired"
	RejectRateLimited RegistrationRejection = "rate_limited"

	maxPendingSize = 1 << 20
)

// Pending is a private checkpoint. Material is the facade's opaque encoding of
// the account credentials, keys and allocators, including any recovered key.
// A nil deadline means the server omitted the field.
type Pending struct {
	Version                 int                   `json:"version"`
	Environment             string                `json:"environment"`
	Number                  string                `json:"number"`
	AttemptID               string                `json:"attemptId"`
	Phase                   RegistrationPhase     `json:"phase"`
	Operation               RegistrationOperation `json:"operation"`
	Rejection               RegistrationRejection `json:"rejection,omitempty"`
	SessionID               string                `json:"sessionId,omitempty"`
	Challenges              []string              `json:"challenges,omitempty"`
	AllowedToRequestCode    bool                  `json:"allowedToRequestCode,omitempty"`
	CodeRequested           bool                  `json:"codeRequested,omitempty"`
	NextSMS                 *time.Time            `json:"nextSms,omitempty"`
	NextCall                *time.Time            `json:"nextCall,omitempty"`
	NextVerificationAttempt *time.Time            `json:"nextVerificationAttempt,omitempty"`
	RetrySMS                *time.Time            `json:"retrySms,omitempty"`
	RetryCall               *time.Time            `json:"retryCall,omitempty"`
	RetryRefresh            *time.Time            `json:"retryRefresh,omitempty"`
	RetryVerification       *time.Time            `json:"retryVerification,omitempty"`
	RetryAt                 *time.Time            `json:"retryAt,omitempty"`
	LockUntil               *time.Time            `json:"lockUntil,omitempty"`
	AttemptsLeft            *int                  `json:"attemptsLeft,omitempty"`
	Material                []byte                `json:"material,omitempty"`
	ACI                     string                `json:"aci,omitempty"`
	PNI                     string                `json:"pni,omitempty"`
	DeviceID                int                   `json:"deviceId,omitempty"`
	UploadScope             string                `json:"uploadScope,omitempty"`
	PublicationToken        string                `json:"publicationToken,omitempty"`
}

func validPrimaryID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id != uuid.Nil && id.String() == value
}

func (p *Pending) valid(number string) bool {
	if p == nil || p.Version != 1 || p.Environment != "production" || p.Number != number || p.AttemptID == "" {
		return false
	}

	if !p.validScope() {
		return false
	}

	if p.AttemptsLeft != nil && *p.AttemptsLeft < 0 {
		return false
	}

	return p.validIntent() && p.validPublication()
}

func (p *Pending) validScope() bool {
	return p.UploadScope == "" || p.Operation == OpSetup && (p.UploadScope == "aci" || p.UploadScope == "pni")
}

func (p *Pending) validPublication() bool {
	if p.Phase != PhaseAccepted && p.Phase != PhasePublished && p.Phase != PhaseReady {
		return p.ACI == "" && p.PNI == "" && p.DeviceID == 0 && p.PublicationToken == ""
	}

	return p.DeviceID == 1 && validPrimaryID(p.ACI) && validPrimaryID(p.PNI) && p.ACI != p.PNI
}

func (p *Pending) validIntent() bool {
	if p.Phase != PhaseRejected && p.Rejection != "" {
		return false
	}

	if (p.SessionID == "") != (p.Phase == PhaseStarting) {
		return false
	}

	if len(p.Material) == 0 {
		switch p.Phase {
		case PhaseStarting:
			return p.Operation == OpStart
		case PhaseSession:
			return slices.Contains([]RegistrationOperation{OpNone, OpCaptcha, OpSMS, OpVoice, OpVerify}, p.Operation)
		case PhaseVerified:
			return p.Operation == OpNone
		case PhaseLocked, PhaseRecovered, PhaseRejected, PhaseAccepted, PhasePublished, PhaseReady:
			return false
		}

		return false
	}

	return p.validAccountIntent()
}

func (p *Pending) validAccountIntent() bool {
	switch p.Phase {
	case PhaseVerified, PhaseRecovered:
		return slices.Contains([]RegistrationOperation{OpNone, OpCreate}, p.Operation)
	case PhaseLocked:
		return slices.Contains([]RegistrationOperation{OpNone, OpRestore, OpCreate}, p.Operation)
	case PhaseRejected:
		return p.Operation == OpNone && slices.Contains([]RegistrationRejection{
			RejectDenied, RejectTransfer, RejectExpired, RejectRateLimited,
		}, p.Rejection)
	case PhaseAccepted:
		return p.Operation == OpNone && (p.PublicationToken == "" || isToken(p.PublicationToken))
	case PhasePublished, PhaseReady:
		return p.validSetup()
	case PhaseStarting, PhaseSession:
		return false
	}

	return false
}

func (p *Pending) validSetup() bool {
	return isToken(p.PublicationToken) && (p.Operation == OpNone || (p.Phase == PhasePublished && p.Operation == OpSetup))
}

func (p *Pending) canRetire() bool {
	switch p.Phase {
	case PhaseStarting, PhaseSession, PhaseRejected, PhaseReady:
		return true
	case PhaseVerified:
		return p.Operation == OpNone
	case PhaseLocked, PhaseRecovered, PhaseAccepted, PhasePublished:
		return false
	}

	return false
}

func (p *Pending) follows(old *Pending) bool {
	if old == nil {
		return p.Phase == PhaseStarting
	}

	if p.AttemptID != old.AttemptID || (old.SessionID != "" && p.SessionID != old.SessionID) {
		return false
	}
	// Only a successful restore replaces provisional entropy in the opaque encoding.
	if old.Operation == OpRestore && p.Phase == PhaseRecovered {
		return p.Operation == OpNone
	}

	if len(old.Material) > 0 && !bytes.Equal(old.Material, p.Material) {
		return false
	}

	return p.validStep(old)
}

func (p *Pending) validStep(old *Pending) bool {
	if old.Operation == OpCreate {
		// A verified session cannot resolve an ambiguous creation.
		return p.Operation == OpNone && p.PublicationToken == "" &&
			slices.Contains([]RegistrationPhase{PhaseRejected, PhaseLocked, PhaseAccepted}, p.Phase)
	}

	if p.Phase == PhaseRejected {
		// A session refresh can prove expiry before another creation request.
		return old.Phase == PhaseLocked && old.Operation == OpNone && p.Rejection == RejectExpired
	}

	if slices.Contains([]RegistrationPhase{PhaseAccepted, PhasePublished}, old.Phase) {
		return p.followsAcceptance(old)
	}

	if old.Operation != OpNone && p.Operation != OpNone {
		return p.recordsStartDelay(old)
	}

	return p.validPhaseChange(old.Phase)
}

// An unsuccessful start can return Retry-After without a session ID.
// Only checkpoint that delay once, keeping the original start intent.
func (p *Pending) recordsStartDelay(old *Pending) bool {
	return old.Phase == PhaseStarting && p.Phase == PhaseStarting && old.RetryAt == nil && p.RetryAt != nil
}

func (p *Pending) validPhaseChange(from RegistrationPhase) bool {
	switch from {
	case PhaseStarting, PhaseSession:
		return p.Phase == PhaseSession || (p.Phase == PhaseVerified && p.Operation == OpNone)
	case PhaseVerified, PhaseLocked, PhaseRecovered:
		return p.Phase == from
	case PhaseRejected, PhaseAccepted, PhasePublished, PhaseReady:
		return false
	}

	return false
}

func (p *Pending) followsAcceptance(old *Pending) bool {
	if p.ACI != old.ACI || p.PNI != old.PNI {
		return false
	}

	if old.Phase == PhaseAccepted && p.Phase == PhaseAccepted {
		return true
	}

	if p.PublicationToken != old.PublicationToken {
		return false
	}

	return p.followsSetup(old)
}

func (p *Pending) followsSetup(old *Pending) bool {
	if old.UploadScope != "" && (p.Operation != OpSetup || p.UploadScope != "" && p.UploadScope != old.UploadScope) {
		return false
	}

	return p.Phase == PhasePublished || (p.Phase == PhaseReady && old.Operation == OpSetup)
}

// Registration holds one number lock across all checkpoints of one command.
// A failed write requires closing and reopening before continuing.
type Registration struct {
	dir          *Dir
	number       string
	folder, lock *os.File
	failed       bool
}

// CheckFree briefly takes the registry lock to check the number again.
func (j *Registration) CheckFree() error {
	err := j.check()
	if err != nil {
		return err
	}

	return j.dir.withRegistry(func(reg *registry) error {
		entries, err := reg.accounts()
		if err != nil {
			return err
		}

		for _, entry := range entries {
			if entry.Number == j.number {
				return ErrImportCollision
			}
		}

		return nil
	})
}

// Load returns nil for a missing state file. Never expose decoder errors,
// which can include private data. Require the exact v1 encoding to reject
// duplicate, omitted and unknown fields and trailing content.
func (j *Registration) Load() (*Pending, error) {
	err := j.check()
	if err != nil {
		return nil, err
	}

	data, err := j.read()
	if err != nil || data == nil {
		return nil, err
	}

	var pending Pending
	if json.Unmarshal(data, &pending) != nil || !pending.valid(j.number) {
		return nil, ErrRegistrationState
	}

	canonical, err := json.Marshal(&pending)
	if err != nil || !bytes.Equal(data, canonical) {
		return nil, ErrRegistrationState
	}

	return &pending, nil
}

// Save validates against the durable checkpoint, never the caller's mutable copy.
func (j *Registration) Save(p *Pending) error {
	old, err := j.Load()
	if err != nil {
		return err
	}

	if !p.valid(j.number) || !p.follows(old) {
		return ErrRegistrationState
	}

	return j.checkpoint(p)
}

// DelayRefresh preserves the exact outstanding session mutation while
// checkpointing a rate limit on the read-only session lookup.
func (j *Registration) DelayRefresh(until time.Time) error {
	p, err := j.Load()
	if err != nil {
		return err
	}

	if p == nil || (p.Phase != PhaseSession && p.Phase != PhaseVerified) || p.Operation == OpCreate {
		return ErrRegistrationState
	}

	p.RetryRefresh = &until

	return j.checkpoint(p)
}

// CancelUnsentCreate requires confirmation that the transport never began
// writing the request. A restart or missing reply cannot provide that proof.
func (j *Registration) CancelUnsentCreate(attemptID string) error {
	p, err := j.Load()
	if err != nil {
		return err
	}

	if p == nil || p.AttemptID != attemptID || p.Operation != OpCreate {
		return ErrRegistrationState
	}

	p.Operation = OpNone

	return j.checkpoint(p)
}

// Retire removes an abandoned pre-creation session or a durable ready
// checkpoint. Ambiguous creation and unfinished setup must remain resumable.
func (j *Registration) Retire() error {
	pending, err := j.Load()
	if err != nil || pending == nil {
		return err
	}

	if !pending.canRetire() {
		return ErrRegistrationState
	}

	err = j.remove()
	j.failed = err != nil

	return err
}

// Close releases the number lock.
func (j *Registration) Close() error {
	if j.lock == nil {
		return nil
	}

	err := errors.Join(j.folder.Close(), j.lock.Close())
	j.lock = nil

	if err != nil {
		return fmt.Errorf("close registration: %w", err)
	}

	return nil
}

func (j *Registration) checkpoint(p *Pending) error {
	data, err := json.Marshal(p)
	if err != nil || len(data) > maxPendingSize {
		return ErrRegistrationState
	}

	err = j.write(data)
	j.failed = err != nil

	return err
}

func (j *Registration) check() error {
	if j.lock == nil {
		return os.ErrClosed
	}

	if j.failed {
		return ErrRegistrationState
	}

	return nil
}
