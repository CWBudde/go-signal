//go:build linux && (cgo || libsignal_go)

package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/cmd"
	"github.com/cwbudde/go-signal/internal/signal"
	"golang.org/x/sys/unix"
)

const (
	regNumber    = "+12025550111"
	regVerb      = "register"
	verifyVerb   = "verify"
	codeFD       = "--code-fd"
	pinFD        = "--pin-fd"
	privateValue = "NEVER_PRINT"
)

var errPrivate = errors.New(privateValue)

type registrationProbe struct {
	calls  int
	verb   string
	req    signal.RegistrationRequest
	result signal.RegistrationResult
	err    error
}

func (probe *registrationProbe) Register(_ context.Context, req signal.RegistrationRequest,
) (signal.RegistrationResult, error) {
	probe.calls++
	probe.verb = regVerb
	probe.req = req

	return probe.result, probe.err
}

func (probe *registrationProbe) Verify(_ context.Context, req signal.RegistrationRequest,
) (signal.RegistrationResult, error) {
	probe.calls++
	probe.verb = verifyVerb
	probe.req = req

	return probe.result, probe.err
}

func (probe *registrationProbe) run(t *testing.T, config string, args ...string) (string, error) {
	t.Helper()

	var out, diagnostics bytes.Buffer

	root := cmd.NewRootCmd(noLiveClient(t), cmd.WithRegistrar(probe))
	root.SetOut(&out)
	root.SetErr(&diagnostics)
	root.SetIn(strings.NewReader(privateValue))
	root.SetArgs(append([]string{"--verbose", avatarConfigFlag, daemonConfigFile(t, config)}, args...))

	err := root.ExecuteContext(t.Context())
	if diagnostics.Len() != 0 || strings.Contains(out.String()+fmt.Sprint(err), privateValue) {
		t.Fatal("premature prompt or disclosure")
	}

	return out.String(), err
}

//nolint:paralleltest // Tests an empty environment selector.
func TestRegistrationCommand(t *testing.T) {
	probe := &registrationProbe{}
	for _, args := range [][]string{
		{regVerb},
		{verifyVerb, regNumber, privateValue},
		{regVerb, "+012345"},
		{verifyVerb, privateValue},
		{regVerb, regNumber, "--account="},
		{"-a", privateValue, verifyVerb, regNumber},
		{regVerb, regNumber, codeFD, "1"},
		{verifyVerb, regNumber, "--voice"},
		{verifyVerb, regNumber, "--pin=" + privateValue},
		{regVerb, regNumber, "--captcha-fd=" + privateValue},
		{verifyVerb, regNumber, pinFD, "-1"},
		{verifyVerb, regNumber, "-o", privateValue},
		{regVerb, regNumber, "--log-format", privateValue},
	} {
		out, err := probe.run(t, "", args...)
		if err == nil || out != "" || probe.calls != 0 {
			t.Fatal("invalid arguments accepted", args)
		}
	}

	for _, cfg := range []string{"account: ''", "account: selected", "account:", ""} {
		if cfg == "" {
			t.Setenv("GOSIGNAL_ACCOUNT", "")
		}

		_, err := probe.run(t, cfg, regVerb, regNumber)
		if err == nil || probe.calls != 0 {
			t.Fatal("selector accepted")
		}
	}
}

//nolint:cyclop // Check forwarding and exit status for every action.
func TestRegistrationCommandStatus(t *testing.T) {
	t.Parallel()

	for _, action := range []string{
		"code_requested", "captcha_required", "code_required",
		signal.ActionVerified, "lock_required", signal.ActionUncertain, "published", signal.ActionReady,
		"retry_later", "registration_required", "unsupported",
	} {
		probe := &registrationProbe{result: signal.RegistrationResult{Action: action}}
		verb, exit := verifyVerb, cmd.ExitFailure

		switch action {
		case signal.ActionCodeRequested:
			verb, exit = regVerb, cmd.ExitOK
		case signal.ActionReady:
			exit = cmd.ExitOK
		}

		out, err := probe.run(t, "data-dir: private", verb, regNumber)
		if out != "Registration: "+action+"\n" || cmd.ExitCode(err) != exit ||
			probe.verb != verb || probe.req.DataDir != "private" || probe.req.Number != regNumber ||
			probe.req.Voice || probe.req.Resend || probe.calls != 1 {
			t.Fatal(action, out, err)
		}
	}

	probe := &registrationProbe{
		result: signal.RegistrationResult{
			Action: signal.ActionUncertain,
			Next:   "register " + regNumber + " --voice --resend",
		},
		err: errPrivate,
	}
	out, err := probe.run(t, "", regVerb, regNumber, "--voice", "--resend", "-o", "json")

	want := `{"version":1,"registration":{"action":"uncertain","next":"register +12025550111 --voice --resend"}}` + "\n"
	if out != want || err == nil || !probe.req.Voice || !probe.req.Resend {
		t.Fatal(out, err)
	}
}

func TestRegistrationCommandInput(t *testing.T) {
	t.Parallel()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()

	probe := &registrationProbe{}
	fd := strconv.Itoa(int(reader.Fd()))
	_, _ = probe.run(t, "", verifyVerb, regNumber, codeFD, fd, pinFD, fd)

	go func() {
		_, _ = writer.WriteString("123-")
		_, _ = writer.WriteString("456\r\n 01\b\x7f23 \n")
	}()

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	code, err := probe.req.Read(ctx, signal.SecretCode)
	if err != nil || string(code) != "123-456" {
		t.Fatal("fragmented code", err)
	}

	pin, err := probe.req.Read(ctx, signal.SecretPIN)
	if err != nil || string(pin) != " 01\b\x7f23 " {
		t.Fatal("pin", err)
	}

	short, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()

	_, err = probe.req.Read(short, signal.SecretCode)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("cancellation", err)
	}

	for _, args := range [][]string{nil, {pinFD, strconv.Itoa(int(writer.Fd()))}} {
		_, _ = probe.run(t, "", append([]string{verifyVerb, regNumber}, args...)...)

		_, err = probe.req.Read(ctx, signal.SecretPIN)
		if err == nil || ctx.Err() != nil {
			t.Fatal("absent terminal or unreadable descriptor must fail immediately", err)
		}
	}
}

func TestRegistrationCommandSize(t *testing.T) {
	t.Parallel()

	file, err := os.CreateTemp(t.TempDir(), "captcha")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	value := strings.Repeat("x", 64<<10)

	_, err = file.WriteString(value + "\r\n" + value + "x\n")
	if err != nil {
		t.Fatal(err)
	}

	_, err = file.Seek(0, 0)
	if err != nil {
		t.Fatal(err)
	}

	probe := &registrationProbe{}
	_, _ = probe.run(t, "", regVerb, regNumber, "--captcha-fd", strconv.Itoa(int(file.Fd())))

	got, err := probe.req.Read(t.Context(), signal.SecretCaptcha)
	if err != nil || string(got) != value {
		t.Fatal("boundary", err)
	}

	_, err = probe.req.Read(t.Context(), signal.SecretCaptcha)
	if err == nil {
		t.Fatal("oversized accepted")
	}
}

func registrationPTY(t *testing.T) (*os.File, *os.File) {
	t.Helper()

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = master.Close() })

	err = unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0)
	if err != nil {
		t.Fatal(err)
	}

	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}

	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = slave.Close() })

	return master, slave
}

type promptWriter struct {
	bytes.Buffer

	fd       int
	onPrompt func()
	hidden   bool
}

func (prompt *promptWriter) Write(data []byte) (int, error) {
	if prompt.Len() == 0 {
		settings, err := unix.IoctlGetTermios(prompt.fd, unix.TCGETS)
		prompt.hidden = err == nil && settings.Lflag&unix.ECHO == 0
		prompt.onPrompt()
	}

	_, _ = prompt.Buffer.Write(data)

	return len(data), nil
}

func TestRegistrationCommandTerminal(t *testing.T) {
	t.Parallel()
	_, slave := registrationPTY(t)
	probe := &registrationProbe{result: signal.RegistrationResult{Action: signal.ActionReady}}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	prompt := &promptWriter{fd: int(slave.Fd()), onPrompt: cancel}
	root := cmd.NewRootCmd(noLiveClient(t), cmd.WithRegistrar(probe))
	root.SetIn(slave)
	root.SetErr(prompt)
	root.SetOut(&bytes.Buffer{})
	root.SetArgs([]string{avatarConfigFlag, daemonConfigFile(t, ""), verifyVerb, regNumber})

	err := root.ExecuteContext(ctx)
	if err != nil || prompt.Len() != 0 {
		t.Fatal("unexpected input before callback", err)
	}

	before, err := unix.IoctlGetTermios(prompt.fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}

	_, err = probe.req.Read(ctx, signal.SecretPIN)
	if !errors.Is(err, context.Canceled) || !prompt.hidden || prompt.String() != "Registration lock PIN: \n" {
		t.Fatal("unsafe prompt", err)
	}

	after, err := unix.IoctlGetTermios(prompt.fd, unix.TCGETS)
	if err != nil || *before != *after {
		t.Fatal("terminal not restored", err)
	}
}

func TestRegistrationCommandErase(t *testing.T) {
	t.Parallel()

	for _, erase := range []byte{'\b', 0x7f, '#'} {
		master, slave := registrationPTY(t)
		descriptor := int(slave.Fd())

		settings, err := unix.IoctlGetTermios(descriptor, unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}

		settings.Cc[unix.VERASE] = erase
		if unix.IoctlSetTermios(descriptor, unix.TCSETS, settings) != nil {
			t.Fatal("configure erase")
		}

		probe := &registrationProbe{result: signal.RegistrationResult{Action: signal.ActionReady}}
		prompt := &promptWriter{fd: descriptor, onPrompt: func() {
			_, _ = master.WriteString(string(erase) + "1x" + string(erase) + "é" + string(erase) + "2\n")
		}}
		root := cmd.NewRootCmd(noLiveClient(t), cmd.WithRegistrar(probe))
		root.SetIn(slave)
		root.SetErr(prompt)
		root.SetOut(&bytes.Buffer{})
		root.SetArgs([]string{avatarConfigFlag, daemonConfigFile(t, ""), verifyVerb, regNumber})

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)

		err = root.ExecuteContext(ctx)
		if err != nil {
			cancel()
			t.Fatal(err)
		}

		pin, err := probe.req.Read(ctx, signal.SecretPIN)

		cancel()

		if err != nil || !prompt.hidden || string(pin) != "12" {
			t.Errorf("terminal erase %d failed", erase)
		}
	}
}
