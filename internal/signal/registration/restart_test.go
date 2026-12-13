//go:build linux && (cgo || libsignal_go)

package registration_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/gob"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	reg "github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/rs/zerolog"
)

const (
	svrTestUser     = "svr-user"
	svrTestPassword = "svr-password"
	lockReply       = "lock"
	getSession      = "get"
	aciScope        = "aci"
	afterRetirement = "retired"
	lostLockedPost  = "locked-post"
	afterDelivery   = "delivery"
	stopped         = 72
	sent            = "start sms"
	checked         = sent + " get verify"
	created         = checked + " create"
	inventory       = " aci? pni?"
	setup           = inventory + " aci pni"
	locked          = checked + " lock"
	restored        = locked + " restore"
)

// Each half must match independently. In particular a lost creation reply
// (including a refreshed 423 or proof) allows no further request.
type restartCase struct {
	stop, before, after, action string
}

func restartCases() []restartCase {
	return []restartCase{
		{string(store.OpStart), string(store.OpStart), "", signal.ActionRegistrationRequired},
		{string(store.PhaseSession), string(store.OpStart), "get captcha sms", signal.ActionCodeRequested},
		{string(store.OpCaptcha), "start captcha", "get sms", signal.ActionCodeRequested},
		{string(store.OpSMS), sent, getSession, signal.ActionCodeRequired},
		{testVoice, "start voice", getSession, signal.ActionCodeRequired},
		{afterDelivery, sent, "get verify create" + setup, signal.ActionReady},
		{"verify", checked, "get create" + setup, signal.ActionReady},
		{signal.ActionVerified, checked, "get create" + setup, signal.ActionReady},
		{"keys", checked, "get create" + setup, signal.ActionReady},
		{"create", created, "", signal.ActionUncertain},
		{string(store.PhaseRejected), created, "", signal.ActionRegistrationRequired},
		{string(store.PhaseLocked), locked, "get lock", "lock_required"},
		{lostLockedPost, locked + " get lock", "", signal.ActionUncertain},
		{string(store.OpRestore), restored, "", signal.ActionUncertain},
		{"recovered", restored, "proof" + setup, signal.ActionReady},
		{"proof", restored + " proof", "", signal.ActionUncertain},
		{"accepted", created, strings.TrimSpace(setup), signal.ActionReady},
		{"staged", created, strings.TrimSpace(setup), signal.ActionReady},
		{"installed", created, strings.TrimSpace(setup), signal.ActionReady},
		{signal.ActionPublished, created, strings.TrimSpace(setup), signal.ActionReady},
		{"inventory", created + " aci?", strings.TrimSpace(setup), signal.ActionReady},
		{aciScope, created + inventory + " aci", "aci? pni? pni", signal.ActionReady},
		{"pni", created + setup, "aci? pni?", signal.ActionReady},
		{signal.ActionReady, created + setup, "", signal.ActionReady},
		{afterRetirement, created + setup, "", signal.ActionUncertain},
	}
}

func TestRegistrationRestart(t *testing.T) {
	t.Parallel()

	second := os.Getenv("RESTART_BINARY")
	if second == "" {
		t.Skip("run scripts/test-registration-restart.sh")
	}

	first, err := os.Executable()
	creationOK(t, err)

	for _, testCase := range restartCases() {
		t.Run(testCase.stop, func(t *testing.T) {
			t.Parallel()

			peer := &restartPeer{
				t: t, root: filepath.Join(t.TempDir(), "data"), restartCase: testCase,
				session: reg.Session{ID: testSessionID, NextSMS: new(0), NextCall: new(0), AllowedToRequestCode: true},
			}
			if testCase.stop == string(store.PhaseSession) || testCase.stop == string(store.OpCaptcha) {
				peer.session.AllowedToRequestCode = false
				peer.session.RequestedInformation = []string{string(store.OpCaptcha)}
			}

			checkOther := peer.otherAccount()
			peer.child(first, "interrupt", testCase.before, stopped)
			before := peer.pending()
			peer.child(second, "resume", testCase.after, 0)
			peer.checkResume(before, peer.pending())
			checkOther()
		})
	}
}

type restartPeer struct {
	restartCase

	t         *testing.T
	root      string
	session   reg.Session
	payload   reg.RegistrationPayload
	counts    [2]int
	contended bool
	material  []byte
}

func (peer *restartPeer) pending() *store.Pending {
	t := peer.t
	dir, err := store.OpenDir(peer.root, slog.Default())
	creationOK(t, err)
	j, err := dir.LockRegistration(createNumber)
	creationOK(t, err)
	p, err := j.Load()
	creationOK(t, err)
	creationOK(t, j.Close())

	if p != nil && len(p.Material) > 0 {
		peer.checkMaterial(p)
		m, err := reg.DecodeMaterial(p.Material)
		creationOK(t, err)
		payload, err := m.Payload(testSessionID)
		creationOK(t, err)
		peer.matchKeys(payload)
	}

	return p
}

func (peer *restartPeer) checkResume(before, after *store.Pending) {
	if (before == nil) != (peer.stop == afterRetirement) ||
		(after == nil) != (peer.action == signal.ActionReady || peer.stop == afterRetirement) {
		peer.t.Fatal("premature or missing retirement")
	}

	if before != nil && after != nil && !bytes.Equal(before.Material, after.Material) {
		peer.t.Fatal("material changed")
	}

	if peer.action == signal.ActionUncertain && peer.stop != string(store.OpRestore) && !reflect.DeepEqual(before, after) {
		peer.t.Fatal("ambiguous creation changed")
	}
}

func (peer *restartPeer) matchKeys(payload reg.RegistrationPayload) {
	// Recovery replaces provisional entropy and adds proof. All other fields must survive.
	payload.AccountAttributes.RecoveryPassword = nil

	payload.AccountAttributes.RegistrationLock = ""
	if peer.payload.Password != "" && !reflect.DeepEqual(peer.payload, payload) {
		peer.t.Fatal("registration keys changed")
	}

	peer.payload = payload
}

func (peer *restartPeer) child(binary, mode, want string, code int) {
	t := peer.t

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, binary, "-test.run=^TestRegistrationRestartChild$")

	cmd.Env = append(os.Environ(), "RESTART_MODE="+mode, "RESTART_CASE="+peer.stop, "RESTART_ROOT="+peer.root)
	reader, writer, err := os.Pipe()
	creationOK(t, err)

	defer reader.Close()

	cmd.ExtraFiles = []*os.File{writer}
	input, err := cmd.StdinPipe()
	creationOK(t, err)

	defer input.Close()

	var output bytes.Buffer

	cmd.Stdout, cmd.Stderr = &output, &output
	creationOK(t, cmd.Start())
	creationOK(t, writer.Close())

	trace := peer.serve(reader, input)

	err = cmd.Wait()
	if cmd.ProcessState.ExitCode() != code || trace != want {
		t.Fatalf("%s: %v, trace %q, want %q", mode, err, trace, want)
	}

	if code == 0 && output.String() != "PASS\n" || code != 0 && output.Len() != 0 {
		t.Fatal("unexpected child output")
	}
}

type restartReply struct {
	Name     string
	Response reg.Response
}

func (peer *restartPeer) serve(reader io.Reader, writer io.Writer) string {
	dec, enc := gob.NewDecoder(reader), json.NewEncoder(writer)

	var trace []string

	for {
		var req reg.Request

		err := dec.Decode(&req)
		if errors.Is(err, io.EOF) {
			break
		}

		creationOK(peer.t, err)
		peer.observe(req)
		reply := peer.reply(req)
		trace = append(trace, reply.Name)
		creationOK(peer.t, enc.Encode(reply))
	}

	return strings.Join(trace, " ")
}

func (peer *restartPeer) reply(req reg.Request) restartReply {
	state := &peer.session
	reply := restartReply{Response: reg.Response{Session: state}}

	switch req.Operation {
	case reg.Start:
		if peer.stop == string(store.OpStart) {
			peer.contend()
		}

		reply.Name = string(store.OpStart)
	case reg.Resume:
		reply.Name = getSession
	case reg.Captcha:
		reply.Name = string(store.OpCaptcha)
		state.AllowedToRequestCode = true
		state.RequestedInformation = nil
	case reg.Deliver:
		reply.Name = req.Delivery
		state.NextVerificationAttempt = new(0)
	case reg.Verify:
		reply.Name = "verify"
		state.Verified = true
	case reg.Create:
		return peer.create(req.Payload)
	case reg.Inventory, reg.Upload:
		return peer.keys(req)
	case 0:
		reply.Name = string(store.OpRestore)
	}

	return reply
}

func (peer *restartPeer) create(payload reg.RegistrationPayload) restartReply {
	peer.matchKeys(payload)

	name := "create"
	if payload.AccountAttributes.RegistrationLock != "" {
		name = "proof"
	} else if strings.Contains(peer.before, " lock") {
		return restartReply{lockReply, reg.Response{Lock: &reg.LockChallenge{
			TimeRemaining: time.Minute,
		}}}
	}

	return restartReply{name, reg.Response{Acceptance: &reg.Acceptance{
		Number: createNumber, ACI: createACI, PNI: createPNI, DeviceID: 1,
	}}}
}

func (peer *restartPeer) keys(req reg.Request) restartReply {
	if peer.payload.Password == "" || req.Auth.Password != peer.payload.Password || req.Auth.Username != createACI+".1" {
		peer.t.Fatal("changed setup credentials")
	}

	name, index := aciScope, 0
	if req.PNI {
		name, index = "pni", 1
	}

	if req.Operation == reg.Upload {
		peer.counts[index] = 100
		return restartReply{Name: name}
	}

	count := peer.counts[index]

	return restartReply{name + "?", reg.Response{Inventory: &reg.Counts{EC: count, PQ: count}}}
}

type restartClient struct {
	restartCase

	t         *testing.T
	interrupt bool
	enc       *gob.Encoder
	dec       *json.Decoder
	locks     int
}

func (client *restartClient) Do(_ context.Context, req reg.Request) (reg.Response, error) {
	// The parent tracks both inventories. Batch contents are checked by TestRegistrationSetup.
	req.Keys = nil
	creationOK(client.t, client.enc.Encode(req))

	var reply restartReply
	creationOK(client.t, client.dec.Decode(&reply))

	if reply.Name == lockReply {
		client.locks++
		reply.Response.Lock.SVR2Credentials = &reg.Credentials{Username: svrTestUser, Password: svrTestPassword}
	}

	if client.interrupt && client.shouldStop(reply.Name) {
		os.Exit(stopped)
	}

	if reply.Name == lockReply {
		return reply.Response, reg.ErrLocked
	}

	if client.stop == string(store.PhaseRejected) && req.Operation == reg.Create {
		return reg.Response{}, reg.ErrDenied
	}

	return reply.Response, nil
}

func TestRegistrationRestartChild(t *testing.T) { //nolint:paralleltest // Dedicated process.
	mode := os.Getenv("RESTART_MODE")
	if mode == "" {
		t.Skip("child process")
	}

	cases := restartCases()
	index := slices.IndexFunc(cases, func(testCase restartCase) bool { return testCase.stop == os.Getenv("RESTART_CASE") })

	pipe := os.NewFile(3, "peer")
	defer pipe.Close()

	client := &restartClient{
		restartCase: cases[index], t: t, interrupt: mode == "interrupt",
		enc: gob.NewEncoder(pipe), dec: json.NewDecoder(os.Stdin),
	}
	service := reg.NewTestService(client, time.Now)
	// A stray restore must never reach the production endpoint.
	service.SetSVR("wss://127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS13}, false)

	req := signal.RegistrationRequest{
		DataDir: os.Getenv("RESTART_ROOT"), Number: createNumber,
		Voice: client.stop == testVoice, Read: client.read,
	}
	if mode == "contend" {
		_, err := service.Verify(t.Context(), req)
		if !errors.Is(err, store.ErrRegistrationBusy) {
			t.Fatal("concurrent lock")
		}

		return
	}

	if client.interrupt {
		client.interruptFlow(service, req)
		t.Fatal("missing interruption")
	}

	client.resume(service, req)
}

func (client *restartClient) read(_ context.Context, kind signal.SecretKind) ([]byte, error) {
	if client.interrupt && client.stop == string(store.PhaseSession) {
		os.Exit(stopped)
	}

	if !client.interrupt && !client.expected(kind) {
		if kind == signal.SecretPIN && client.stop == string(store.PhaseLocked) {
			return nil, os.ErrNotExist
		}

		client.t.Fatal("unexpected repeat prompt")
	}

	switch kind {
	case signal.SecretPIN:
		return []byte("1234"), nil
	case signal.SecretCaptcha:
		return []byte("private-token"), nil
	case signal.SecretCode:
		return []byte("856923"), nil
	}

	return nil, os.ErrInvalid
}

func (client *restartClient) resume(service *reg.Service, req signal.RegistrationRequest) {
	t := client.t

	run := service.Verify

	registration := []string{string(store.PhaseSession), string(store.OpCaptcha), string(store.OpSMS), testVoice}
	if slices.Contains(registration, client.stop) {
		run = service.Register
	}

	result, err := run(t.Context(), req)
	if result.Action != client.action ||
		(err == nil) != (client.action == signal.ActionReady || client.action == signal.ActionCodeRequested) {
		t.Fatalf("resume action %s", result.Action)
	}

	if client.stop == string(store.OpRestore) && !errors.Is(err, reg.ErrPINUncertain) {
		t.Fatal("missing PIN warning")
	}

	if client.stop == afterRetirement && result.Next != "account show -a "+createNumber {
		t.Fatal("missing local inspection")
	}
}

func (client *restartClient) interruptFlow(service *reg.Service, req signal.RegistrationRequest) {
	t := client.t
	ctx := t.Context()
	result, err := service.Register(ctx, req)
	creationOK(t, err)

	if result.Action != signal.ActionCodeRequested {
		t.Fatal(afterDelivery)
	}

	if client.stop == afterDelivery {
		os.Exit(stopped)
	}

	dir, err := store.OpenDir(req.DataDir, slog.Default())
	creationOK(t, err)
	j, err := dir.LockRegistration(createNumber)
	creationOK(t, err)
	p, _, err := service.RunSession(ctx, j, req, true)
	creationOK(t, err)

	switch client.stop {
	case signal.ActionVerified:
		os.Exit(stopped)
	case "keys":
		creationOK(t, reg.PrepareKeys(j, p))
		os.Exit(stopped)
	}

	challenge, err := service.RunCreate(ctx, j, p)
	if client.stop == string(store.PhaseRejected) && errors.Is(err, reg.ErrDenied) {
		os.Exit(stopped)
	}

	creationOK(t, err)

	if challenge != nil {
		client.recoverPIN(service, j, challenge, req, p)
	}

	client.publish(service, j, p, req)
}

func (client *restartClient) recoverPIN(service *reg.Service, j *store.Registration, challenge *reg.LockChallenge,
	req signal.RegistrationRequest, p *store.Pending,
) {
	t := client.t
	switch client.stop {
	case string(store.PhaseLocked):
		os.Exit(stopped)
	case lostLockedPost:
		_, err := service.RunCreate(t.Context(), j, p)
		creationOK(t, err)
		t.Fatal("missing locked POST interruption")
	}

	peer := &restorePeer{creationPeer: &creationPeer{t: t, journal: j}}
	if client.stop != string(store.OpRestore) {
		peer.responseData = svrBytes(t, svrSuccess)
	}

	server := httptest.NewTLSServer(http.HandlerFunc(peer.serve))
	t.Cleanup(server.Close)

	transport, ok := server.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("TLS transport")
	}

	service.SetSVR("wss"+strings.TrimPrefix(server.URL, "https"), transport.TLSClientConfig, true)

	err := service.RunRestore(t.Context(), j, challenge, req)
	if peer.restores.Load() != 1 || t.Failed() {
		t.Fatal(string(store.OpRestore))
	}

	_, notifyErr := client.Do(t.Context(), reg.Request{})
	creationOK(t, notifyErr)

	if client.stop == string(store.OpRestore) && errors.Is(err, reg.ErrPINUncertain) {
		os.Exit(stopped)
	}

	creationOK(t, err)

	if client.stop == "recovered" {
		os.Exit(stopped)
	}

	_, err = service.RunCreate(t.Context(), j, p)
	creationOK(t, err)
}

func (client *restartClient) publish(service *reg.Service, j *store.Registration, p *store.Pending,
	req signal.RegistrationRequest,
) {
	t := client.t
	ctx := t.Context()

	switch client.stop {
	case "accepted":
		os.Exit(stopped)
	case "staged":
		im, err := j.BeginPublication()
		creationOK(t, err)
		creationOK(t, im.Build(ctx, p.ACI, reg.BuildPrimary(p), zerolog.Nop()))
		p.PublicationToken = im.PublicationToken()
		creationOK(t, j.Save(p))
		os.Exit(stopped)
	case "installed":
		creationOK(t, reg.InstallPrimary(ctx, j, p))
		os.Exit(stopped)
	}

	creationOK(t, service.RunPublish(ctx, j, p))

	switch client.stop {
	case signal.ActionPublished:
		os.Exit(stopped)
	case signal.ActionReady:
		creationOK(t, service.BeforeRetirement(ctx, j, p))
		os.Exit(stopped)
	}

	creationOK(t, j.Close())

	result, err := service.Verify(ctx, req)
	creationOK(t, err)

	if client.stop == afterRetirement && result.Action == signal.ActionReady {
		os.Exit(stopped)
	}
}

func (client *restartClient) shouldStop(name string) bool {
	switch client.stop {
	case lostLockedPost:
		return client.locks == 2
	case "inventory":
		return name == "aci?"
	case string(store.OpRestore):
		return false
	default:
		return client.stop == name
	}
}

func (client *restartClient) expected(kind signal.SecretKind) bool {
	return kind == signal.SecretCode && client.stop == afterDelivery ||
		kind == signal.SecretCaptcha && client.stop == string(store.PhaseSession)
}

func (peer *restartPeer) contend() {
	if peer.contended {
		peer.t.Fatal("concurrent start")
	}

	peer.contended = true
	peer.child(os.Getenv("RESTART_BINARY"), "contend", "", 0)
}

// Inspect the durable checkpoint while the child is blocked waiting for a reply.
// Taking the lock here would interfere with the operation under test.
func (peer *restartPeer) observe(req reg.Request) {
	t := peer.t
	paths, err := filepath.Glob(filepath.Join(peer.root, ".registrations", "*", "state.json"))
	creationOK(t, err)

	if len(paths) != 1 {
		t.Fatal("missing durable checkpoint")
	}

	path := paths[0]
	for name, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(name)
		creationOK(t, err)

		if info.Mode().Perm() != mode {
			t.Fatal("insecure checkpoint")
		}
	}

	data, err := os.ReadFile(path)
	creationOK(t, err)

	var p store.Pending
	creationOK(t, json.Unmarshal(data, &p))

	if bytes.Contains(data, []byte("private-token")) || bytes.Contains(data, []byte(svrTestPassword)) {
		t.Fatal("persisted secret")
	}

	expected := map[reg.Operation]store.RegistrationOperation{
		reg.Start: store.OpStart, reg.Captcha: store.OpCaptcha, reg.Deliver: store.RegistrationOperation(req.Delivery),
		reg.Verify: store.OpVerify, reg.Create: store.OpCreate, reg.Inventory: store.OpSetup, reg.Upload: store.OpSetup,
	}
	if op, ok := expected[req.Operation]; ok && p.Operation != op {
		t.Fatal("request without durable intent")
	}

	peer.checkMaterial(&p)
}

func (peer *restartPeer) checkMaterial(p *store.Pending) {
	if len(peer.material) > 0 && !bytes.Equal(peer.material, p.Material) {
		if p.Phase != store.PhaseRecovered {
			peer.t.Fatal("material changed across restart")
		}

		m, err := reg.DecodeMaterial(p.Material)
		creationOK(peer.t, err)

		if !bytes.Equal(m.RecoveredMaster, bytes.Repeat([]byte{42}, 32)) {
			peer.t.Fatal("wrong recovered master")
		}
	}

	peer.material = p.Material
}

func (peer *restartPeer) otherAccount() func() {
	t := peer.t
	dir, err := store.OpenDir(peer.root, slog.Default())
	creationOK(t, err)

	entry := store.AccountEntry{
		Number: "+12025550129", ACI: "33333333-3333-4333-8333-333333333333",
		PNI: "44444444-4444-4444-8444-444444444444", DeviceID: 1,
	}
	material, err := reg.NewMaterial()
	creationOK(t, err)
	encoded, err := material.Encode()
	creationOK(t, err)

	p := &store.Pending{Number: entry.Number, ACI: entry.ACI, PNI: entry.PNI, DeviceID: 1, Material: encoded}
	im, err := dir.BeginImport()
	creationOK(t, err)
	creationOK(t, im.Build(t.Context(), entry.ACI, reg.BuildPrimary(p), zerolog.Nop()))
	creationOK(t, im.Publish(entry))
	creationOK(t, im.Close())

	path := filepath.Join(dir.AccountDir(entry.ACI), "account.db")
	before, err := os.ReadFile(path)
	creationOK(t, err)

	return func() {
		accounts, err := dir.Accounts()
		creationOK(t, err)

		if !slices.Contains(accounts, entry) {
			t.Fatal("unrelated registry entry missing or changed")
		}

		after, err := os.ReadFile(path)
		creationOK(t, err)

		if len(before) == 0 || !bytes.Equal(before, after) {
			t.Fatal("unrelated account data changed")
		}
	}
}
