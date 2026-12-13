//go:build cgo || libsignal_go

package signal_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/signaltest"
)

func TestRegistrationSetupPrimary(t *testing.T) { //nolint:paralleltest // Replaces global HTTP transport.
	transport := fakeServer(t, func(http.ResponseWriter, *http.Request) { t.Error("remote primary delete") })
	primary := signal.Account{Number: seededNumber, ACI: seededACI, DeviceID: 1}
	primaryClient := openSeededClient(t, seedAccounts(t, primary))
	fake := &signaltest.Fake{Linked: []signal.Account{primary}}

	client, err := fake.Factory(t.Context(), signal.Options{})
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = client.Close() }()

	for _, current := range []signal.Client{primaryClient, client} {
		for _, local := range []bool{false, true} {
			_, err = current.Unlink(t.Context(), signal.UnlinkOptions{LocalOnly: local})
			if !errors.Is(err, signal.ErrPrimaryUnlink) {
				t.Fatal(err)
			}
		}

		accounts, err := current.Account(t.Context())
		if err != nil || accounts.DeviceID != 1 {
			t.Fatal("primary removed")
		}
	}

	if transport.calls.Load() != 0 || len(fake.Unlinks()) != 0 {
		t.Fatal("primary unlink")
	}

	_, err = openSeededClient(t, seedAccount(t)).Unlink(t.Context(), signal.UnlinkOptions{LocalOnly: true})
	if err != nil {
		t.Fatal(err)
	}
}
