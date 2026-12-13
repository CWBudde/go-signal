//go:build linux && (cgo || libsignal_go)

// Package registration implements primary registration over Signal chat.
package registration

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/protobuf/signalpb"
	"github.com/cwbudde/mautrix-signal/pkg/signalmeow/web"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

type Operation uint8

const (
	Start Operation = iota + 1
	Resume
	Captcha
	Deliver
	Verify
	Inventory
	Upload
	Create
)

type Request struct {
	Auth                                                 Credentials `json:"-"`
	PNI                                                  bool
	Keys                                                 *KeyBatch
	Operation                                            Operation
	Number, SessionID, Language, Delivery, Captcha, Code string
	Payload                                              RegistrationPayload
}

type RegistrationPayload struct {
	Password              string            `json:"-"`
	SessionID             string            `json:"sessionId"`
	AccountAttributes     AccountAttributes `json:"accountAttributes"`
	SkipDeviceTransfer    bool              `json:"skipDeviceTransfer"`
	ACIIdentityKey        []byte            `json:"aciIdentityKey"`
	PNIIdentityKey        []byte            `json:"pniIdentityKey"`
	ACISignedPreKey       SignedPreKey      `json:"aciSignedPreKey"`
	PNISignedPreKey       SignedPreKey      `json:"pniSignedPreKey"`
	ACIPQLastResortPreKey SignedPreKey      `json:"aciPqLastResortPreKey"`
	PNIPQLastResortPreKey SignedPreKey      `json:"pniPqLastResortPreKey"`
}

type AccountAttributes struct {
	FetchesMessages                bool            `json:"fetchesMessages"`
	PNIRegistrationID              uint16          `json:"pniRegistrationId"`
	RecoveryPassword               []byte          `json:"recoveryPassword"`
	RegistrationID                 uint16          `json:"registrationId"`
	RegistrationLock               string          `json:"registrationLock,omitempty"`
	UnidentifiedAccessKey          [16]byte        `json:"unidentifiedAccessKey"`
	UnrestrictedUnidentifiedAccess bool            `json:"unrestrictedUnidentifiedAccess"`
	Capabilities                   map[string]bool `json:"capabilities"`
	DiscoverableByPhoneNumber      bool            `json:"discoverableByPhoneNumber"`
}

type SignedPreKey struct {
	KeyID     uint32 `json:"keyId"`
	PublicKey []byte `json:"publicKey"`
	Signature []byte `json:"signature"`
}

type Response struct {
	Inventory  *Counts
	Session    *Session
	Acceptance *Acceptance
	Lock       *LockChallenge
	RetryAfter *int
}

type Session struct {
	ID                      string   `json:"id"`
	AllowedToRequestCode    bool     `json:"allowedToRequestCode"`
	Verified                bool     `json:"verified"`
	NextSMS                 *int     `json:"nextSms"`
	NextCall                *int     `json:"nextCall"`
	NextVerificationAttempt *int     `json:"nextVerificationAttempt"`
	RequestedInformation    []string `json:"requestedInformation"`
}

type Acceptance struct {
	ACI      string `json:"uuid"`
	PNI      string `json:"pni"`
	Number   string `json:"number"`
	DeviceID int    `json:"deviceId"`
}

type LockChallenge struct {
	TimeRemaining   time.Duration
	SVR2Credentials *Credentials `json:"-"`
}

type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

var (
	ErrInvalidRequest = errors.New("invalid registration request")
	ErrMalformed      = errors.New("malformed registration response")
	ErrDenied         = errors.New("registration request denied")
	ErrTransfer       = errors.New("device transfer unsupported")
	ErrLocked         = errors.New("registration lock required")
	ErrRateLimited    = errors.New("registration rate limited")
	ErrExpired        = errors.New("registration session expired")
	ErrUnavailable    = errors.New("verification delivery unavailable")
	ErrNotReady       = errors.New("verification not ready")
)

const (
	sessionPath              = "/v1/verification/session"
	maxStatus                = 599
	statusCodeNotDeliverable = 440
	requestID                = 1 // One fresh websocket per request.
)

// The pinned SessionId accepts RFC 3986 unreserved characters and selected sub-delims.
var (
	sessionPattern  = regexp.MustCompile(`^[a-zA-Z0-9_.~!$&,()*+;=:@-]+$`)
	languagePattern = regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)
	numberPattern   = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)
)

func validID(id string) bool {
	return id != "." && id != ".." && sessionPattern.MatchString(id)
}

func (r Request) frame() ([]byte, error) {
	msg := &signalpb.WebSocketRequestMessage{Id: proto.Uint64(requestID)}

	if !r.authenticated() && r.Operation != Start && r.Operation != Create && !validID(r.SessionID) {
		return nil, ErrInvalidRequest
	}

	body, err := r.populate(msg)
	if err != nil {
		return nil, err
	}

	if body != nil {
		msg.Headers = append(msg.Headers, "content-type: application/json")

		msg.Body, err = json.Marshal(body)
		if err != nil {
			return nil, ErrInvalidRequest
		}
	}

	if r.Operation == Create {
		auth := base64.StdEncoding.EncodeToString([]byte(r.Number + ":" + r.Payload.Password))
		msg.Headers = append(msg.Headers, "authorization: Basic "+auth)
	}

	frame, err := proto.Marshal(&signalpb.WebSocketMessage{Type: signalpb.WebSocketMessage_REQUEST.Enum(), Request: msg})
	if err != nil {
		return nil, ErrInvalidRequest
	}

	return frame, nil
}

func (r Request) populate(msg *signalpb.WebSocketRequestMessage) (any, error) {
	path := sessionPath + "/" + url.PathEscape(r.SessionID)
	msg.Path = new(path)

	switch r.Operation {
	case Inventory, Upload:
		return r.keyRequest(msg)
	case Resume:
		msg.Verb = new(http.MethodGet)
		return nil, nil //nolint:nilnil // GET has no request body.
	case Captcha:
		if r.Captcha == "" {
			return nil, ErrInvalidRequest
		}

		msg.Verb = new(http.MethodPatch)

		return map[string]string{"captcha": r.Captcha}, nil
	case Deliver:
		return r.delivery(msg, path)
	case Start, Create:
		return r.post(msg)
	case Verify:
		if r.Code == "" {
			return nil, ErrInvalidRequest
		}

		msg.Verb = new(http.MethodPut)
		msg.Path = new(path + "/code")

		return map[string]string{"code": r.Code}, nil
	default:
		return nil, ErrInvalidRequest
	}
}

func (r Request) post(msg *signalpb.WebSocketRequestMessage) (any, error) {
	if !numberPattern.MatchString(r.Number) {
		return nil, ErrInvalidRequest
	}

	msg.Verb = new(http.MethodPost)
	if r.Operation == Start {
		msg.Path = new(sessionPath)
		return map[string]string{"number": r.Number}, nil
	}

	if !validID(r.Payload.SessionID) || r.Payload.Password == "" ||
		(r.SessionID != "" && r.SessionID != r.Payload.SessionID) {
		return nil, ErrInvalidRequest
	}

	msg.Path = new("/v1/registration")

	return r.Payload, nil
}

func (r Request) delivery(msg *signalpb.WebSocketRequestMessage, path string) (any, error) {
	if r.Delivery != "sms" && r.Delivery != "voice" {
		return nil, ErrInvalidRequest
	}

	if r.Language != "" {
		if !languagePattern.MatchString(r.Language) {
			return nil, ErrInvalidRequest
		}

		msg.Headers = append(msg.Headers, "accept-language: "+r.Language)
	}

	msg.Verb = new(http.MethodPost)
	msg.Path = new(path + "/code")

	return map[string]string{"transport": r.Delivery, "client": web.SignalAgent}, nil
}

func (r Request) decode(frame []byte) (Response, error) {
	var msg signalpb.WebSocketMessage
	if proto.Unmarshal(frame, &msg) != nil || msg.GetType() != signalpb.WebSocketMessage_RESPONSE ||
		msg.GetRequest() != nil || msg.GetResponse().GetId() != requestID {
		return Response{}, ErrMalformed
	}

	reply := msg.GetResponse()

	status := reply.GetStatus()
	if status < http.StatusOK || status > maxStatus {
		return Response{}, ErrMalformed
	}

	if status >= http.StatusInternalServerError {
		return Response{}, ErrTransport
	}

	return r.parseReply(reply)
}

func (r Request) parseReply(reply *signalpb.WebSocketResponseMessage) (Response, error) {
	status := reply.GetStatus()

	var (
		jsonBody []byte
		result   Response
	)

	for _, line := range reply.GetHeaders() {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			return Response{}, ErrMalformed
		}

		value = strings.TrimSpace(value)

		switch strings.ToLower(key) {
		case "content-type":
			if strings.EqualFold(value, "application/json") {
				jsonBody = reply.GetBody()
			}
		case "retry-after":
			delay, err := strconv.ParseUint(value, 10, 31)
			if err != nil {
				return Response{}, ErrMalformed
			}

			result.RetryAfter = new(int(delay))
		}
	}

	if r.authenticated() {
		return r.keyReply(status, jsonBody, result)
	}

	if status >= http.StatusMultipleChoices {
		err := r.rejection(&result, status, jsonBody)
		return result, err
	}

	return r.registrationReply(jsonBody, result)
}

func (r Request) registrationReply(jsonBody []byte, result Response) (Response, error) {
	if r.Operation == Create {
		return r.acceptance(jsonBody)
	}

	result.Session = r.sessionState(jsonBody, false)
	if result.Session == nil {
		return Response{}, ErrMalformed
	}

	return result, nil
}

// Match encoding/json's case-insensitive struct field lookup, including
// Unicode simple folds. Token decodes escaped names before comparison.
func foldKey(r rune) rune {
	for next := unicode.SimpleFold(r); next > r; next = unicode.SimpleFold(r) {
		r = next
	}

	return r
}

func uniqueKeys(dec *json.Decoder) bool {
	token, err := dec.Token()
	if err != nil {
		return false
	}

	if _, ok := token.(json.Delim); !ok {
		return true
	}

	var seen map[string]bool
	if token == json.Delim('{') {
		seen = make(map[string]bool)
	}

	for dec.More() {
		if seen != nil {
			key, err := dec.Token()

			name, ok := key.(string)
			if err != nil || !ok {
				return false
			}

			folded := strings.Map(foldKey, name)
			if seen[folded] {
				return false
			}

			seen[folded] = true
		}

		if !uniqueKeys(dec) {
			return false
		}
	}

	_, err = dec.Token()

	return err == nil
}

// encoding/json silently treats null as an omitted scalar. Rust applies
// defaults only for missing fields, and permits null for Option fields.
func decodeObject(body []byte, dest any, nonNullable ...string) bool {
	if !json.Valid(body) {
		return false
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	if !uniqueKeys(dec) {
		return false
	}

	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || fields == nil {
		return false
	}

	for key, value := range fields {
		if string(value) != "null" {
			continue
		}

		for _, name := range nonNullable {
			if strings.EqualFold(name, key) {
				return false
			}
		}
	}

	return json.Unmarshal(body, dest) == nil
}

func (r Request) sessionState(body []byte, recovering bool) *Session {
	var state Session
	if !decodeObject(body, &state, "id", "allowedToRequestCode", "verified", "requestedInformation") {
		return nil
	}

	if recovering && state.ID == "" {
		state.ID = r.SessionID
	}

	if !validID(state.ID) || (r.Operation != Start && state.ID != r.SessionID) {
		return nil
	}

	return state.checkedDelays()
}

func (state *Session) checkedDelays() *Session {
	// A null element decoded into []string would silently become empty.
	if slices.Contains(state.RequestedInformation, "") {
		return nil
	}

	for _, delay := range []*int{state.NextSMS, state.NextCall, state.NextVerificationAttempt} {
		if delay != nil && (*delay < 0 || *delay > math.MaxInt32) {
			return nil
		}
	}

	return state
}

func (r Request) acceptance(body []byte) (Response, error) {
	// The registration endpoint establishes primary device 1 even when deviceId is absent.
	accepted := Acceptance{DeviceID: 1}
	if !decodeObject(body, &accepted, "deviceId") || accepted.DeviceID != 1 ||
		(accepted.Number != "" && accepted.Number != r.Number) || accepted.ACI == accepted.PNI {
		return Response{}, ErrMalformed
	}

	for _, id := range []string{accepted.ACI, accepted.PNI} {
		parsed, err := uuid.Parse(id)
		if err != nil || parsed == uuid.Nil || parsed.String() != id {
			return Response{}, ErrMalformed
		}
	}

	return Response{Acceptance: &accepted}, nil
}

func (r Request) rejection(result *Response, status uint32, body []byte) error {
	r.recoverSession(result, status, body)

	if status == http.StatusTooManyRequests || status == http.StatusPreconditionRequired {
		return ErrRateLimited
	}

	if r.Operation == Create {
		switch status {
		case http.StatusConflict:
			return ErrTransfer
		case http.StatusLocked:
			return result.lockChallenge(body)
		case http.StatusUnauthorized:
			return ErrExpired
		default:
			return ErrDenied
		}
	}

	return r.sessionRejection(status, body)
}

func (r Request) sessionRejection(status uint32, body []byte) error {
	switch status {
	case http.StatusBadRequest, http.StatusNotFound:
		if r.Operation != Start {
			return ErrExpired
		}
	case statusCodeNotDeliverable:
		if r.Operation == Deliver {
			return deliveryFailure(body)
		}
	case http.StatusTeapot:
		if r.Operation == Deliver {
			return ErrUnavailable
		}
	case http.StatusConflict:
		if r.Operation == Deliver || r.Operation == Verify {
			return ErrNotReady
		}
	}

	return ErrDenied
}

func deliveryFailure(body []byte) error {
	var failure struct {
		Reason           string `json:"reason"`
		PermanentFailure bool   `json:"permanentFailure"`
	}
	if !decodeObject(body, &failure, "reason", "permanentFailure") {
		return ErrMalformed
	}

	return ErrUnavailable
}

func (result *Response) lockChallenge(body []byte) error {
	var lock struct {
		TimeRemaining *int64       `json:"timeRemaining"`
		Credentials   *Credentials `json:"svr2Credentials"`
	}
	if !decodeObject(body, &lock) || lock.TimeRemaining == nil ||
		*lock.TimeRemaining < 0 || *lock.TimeRemaining > math.MaxInt64/int64(time.Millisecond) {
		return ErrMalformed
	}

	if cred := lock.Credentials; cred != nil && (cred.Username == "" || cred.Password == "") {
		return ErrMalformed
	}

	result.Lock = &LockChallenge{
		TimeRemaining:   time.Duration(*lock.TimeRemaining) * time.Millisecond,
		SVR2Credentials: lock.Credentials,
	}

	return ErrLocked
}

// Only these failures can carry a session. A delivery error document
// would otherwise decode as a valid state with all fields at their defaults.
func (r Request) recoverSession(result *Response, status uint32, body []byte) {
	if r.Operation == Deliver || r.Operation == Verify {
		switch status {
		case http.StatusConflict, http.StatusTooManyRequests:
			result.Session = r.sessionState(body, true)
		case http.StatusTeapot:
			if r.Operation == Deliver {
				result.Session = r.sessionState(body, true)
			}
		}
	}
}

type KeyBatch struct {
	Identity []byte           `json:"identityKey"`
	EC       []map[string]any `json:"preKeys"`
	PQ       []map[string]any `json:"pqPreKeys"`
}

type Counts struct{ EC, PQ int }

func (r Request) authenticated() bool { return r.Operation == Inventory || r.Operation == Upload }

func (r Request) keyRequest(msg *signalpb.WebSocketRequestMessage) (any, error) {
	if r.Auth.Username == "" || r.Auth.Password == "" {
		return nil, ErrInvalidRequest
	}

	msg.Path = new("/v2/keys?identity=aci")
	if r.PNI {
		msg.Path = new("/v2/keys?identity=pni")
	}

	if r.Operation == Inventory {
		msg.Verb = new(http.MethodGet)
		return nil, nil //nolint:nilnil // GET has no request body.
	}

	if r.Keys == nil || len(r.Keys.Identity) == 0 || len(r.Keys.EC) == 0 || len(r.Keys.PQ) == 0 {
		return nil, ErrInvalidRequest
	}

	msg.Verb = new(http.MethodPut)

	return r.Keys, nil
}

func (r Request) keyReply(status uint32, body []byte, result Response) (Response, error) {
	if status == http.StatusTooManyRequests {
		return result, ErrRateLimited
	}

	if status >= http.StatusBadRequest {
		return result, ErrDenied
	}

	if r.Operation == Upload && (status == http.StatusOK || status == http.StatusNoContent) {
		return result, nil
	}

	if r.Operation != Inventory || status != http.StatusOK {
		return Response{}, ErrMalformed
	}

	return parseInventory(body, result)
}

func parseInventory(body []byte, result Response) (Response, error) {
	var counts struct {
		EC *int `json:"count"`
		PQ *int `json:"pqCount"`
	}
	if !decodeObject(body, &counts) ||
		counts.EC == nil || counts.PQ == nil || *counts.EC < 0 || *counts.PQ < 0 ||
		*counts.EC > math.MaxInt32 || *counts.PQ > math.MaxInt32 {
		return Response{}, ErrMalformed
	}

	result.Inventory = &Counts{EC: *counts.EC, PQ: *counts.PQ}

	return result, nil
}
