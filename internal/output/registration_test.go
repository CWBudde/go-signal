package output_test

import (
	"bytes"
	"testing"

	"github.com/cwbudde/go-signal/internal/output"
	"github.com/cwbudde/go-signal/internal/signal"
)

func TestRegistrationCommandOutput(t *testing.T) {
	t.Parallel()

	zero := 0

	for _, action := range []string{
		"code_requested", "captcha_required", "code_required",
		signal.ActionVerified, "lock_required", signal.ActionUncertain, "published", signal.ActionReady,
		"retry_later", "registration_required", "unsupported",
	} {
		checkRegistrationOutput(t, signal.RegistrationResult{Action: action}, "Registration: "+action+"\n",
			`{"version":1,"registration":{"action":"`+action+`"}}`)
	}

	checkRegistrationOutput(t, signal.RegistrationResult{
		Action: "lock_required", Next: "verify +12025550111", RetryAfter: &zero, AttemptsLeft: &zero,
	}, "Registration: lock_required\nRetry after: 0 s\nPIN attempts left: 0\nNext: go-signal verify +12025550111\n",
		`{"version":1,"registration":{"action":"lock_required","next":"verify +12025550111",`+
			`"retryAfter":0,"attemptsLeft":0}}`)
	checkRegistrationOutput(t, signal.RegistrationResult{Action: signal.ActionReady, Account: &signal.Account{
		Number: "+12025550111", ACI: "11111111-1111-4111-8111-111111111111",
		PNI: "22222222-2222-4222-8222-222222222222", DeviceID: 1, DeviceName: "private",
	}}, "Registration: ready\nNumber: +12025550111\nACI: 11111111-1111-4111-8111-111111111111\n"+
		"PNI: 22222222-2222-4222-8222-222222222222\nDevice ID: 1\n",
		`{"version":1,"registration":{"action":"ready","account":{"number":"+12025550111",`+
			`"aci":"11111111-1111-4111-8111-111111111111",`+
			`"pni":"22222222-2222-4222-8222-222222222222","deviceId":1}}}`)

	for _, result := range []signal.RegistrationResult{
		{Action: "PRIVATE"},
		{Action: signal.ActionVerified, Next: "https://private.invalid"},
		{Action: signal.ActionReady, Account: &signal.Account{Number: "PRIVATE"}},
	} {
		var out bytes.Buffer

		err := output.New(&out, output.JSON, nil).Registration(result)
		if err == nil || out.Len() != 0 {
			t.Fatal("unsafe registration result")
		}
	}
}

func checkRegistrationOutput(t *testing.T, result signal.RegistrationResult, plain, doc string) {
	t.Helper()

	for format, want := range map[output.Format]string{output.Plain: plain, output.JSON: doc + "\n"} {
		var out bytes.Buffer

		err := output.New(&out, format, nil).Registration(result)
		if err != nil || out.String() != want {
			t.Fatalf("%v: %q, want %q", err, out.String(), want)
		}
	}
}
