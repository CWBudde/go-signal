//go:build linux && (cgo || libsignal_go)

package store_test

import (
	"errors"
	"io"
	"os"
	"testing"

	"github.com/cwbudde/go-signal/internal/store"
)

func TestRegistrationPublicationEmpty(t *testing.T) {
	t.Parallel()

	if (store.Generation{}).MatchesPublication("") || (store.Generation{}).MatchesPublication("token") {
		t.Fatal("missing generation matched")
	}
}

func TestRegistrationPublication(t *testing.T) {
	t.Parallel()

	for _, stop := range store.PublishSteps()[2:] {
		t.Run(stop, func(t *testing.T) {
			t.Parallel()
			dir := openDir(t, io.Discard)
			entry := importedEntry()
			entry.DeviceID = 1
			im := stageImport(t, dir, entry)

			token := im.PublicationToken()
			if token == "" {
				t.Fatal("missing generation matched")
			}

			dir.SetPublishHook(func(step string) error {
				if step == stop {
					return errStop
				}

				return nil
			})

			err := im.PublishChecked(entry, nil)
			if !errors.Is(err, errStop) {
				t.Fatalf("stop: %v", err)
			}

			im.Abandon()
			dir.SetPublishHook(nil)

			entries := stateValue(dir.Accounts())(t)
			if stop == "marked" {
				if len(entries) != 0 {
					t.Fatal("uncommitted device registered")
				}

				wantMissing(t, im.Stage())

				return
			}

			wantPublished(t, dir, entry)

			opened := stateValue(openRegistered(dir, entry.ACI, store.OpenConnected, store.Generation{}))(t)
			defer closeOpened(t, opened)

			if !opened.Generation.MatchesPublication(token) || opened.Generation.MatchesPublication("") {
				t.Fatal("recovered ownership")
			}
		})
	}
}

func TestRegistrationPublicationRace(t *testing.T) {
	const pathRace = "destination path"

	t.Parallel()

	for _, collision := range []string{"linked number", "ACI", "PNI", pathRace} {
		t.Run(collision, func(t *testing.T) {
			t.Parallel()
			dir := openDir(t, io.Discard)
			primary := importedEntry()
			primary.DeviceID = 1
			attempt := stageImport(t, dir, primary)
			winner := store.AccountEntry{
				Number: "+12025550129", ACI: testACI, PNI: "11111111-2222-4333-8444-555555555555", DeviceID: 3,
			}

			switch collision {
			case "linked number":
				winner.Number = primary.Number
				seedRegistered(t, dir, winner)
			case "ACI":
				winner.ACI = primary.ACI
				seedRegistered(t, dir, winner)
			case "PNI":
				winner.PNI = primary.PNI
				publish(t, dir, winner)
			case pathRace:
				seedRegistered(t, dir, winner)
				stateCheck(t, os.Mkdir(dir.AccountDir(primary.ACI), 0o700))
			}

			err := attempt.PublishChecked(primary, nil)
			if !errors.Is(err, store.ErrImportCollision) {
				t.Fatalf("published over winner: %v", err)
			}

			stateCheck(t, attempt.Close())

			if collision == pathRace {
				wantExists(t, dir.AccountDir(primary.ACI))
			}

			wantPublished(t, dir, winner)
		})
	}
}
