//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/accountimport"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

const (
	changedPhase = "changed file"
	finalPhase   = "final"
	snapshotPNI  = "33333333-3333-4333-8333-333333333333"
)

//nolint:cyclop // Validate the full result, WAL, registry and retry together.
func TestAccountImportPublication(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	db := openSQLFixture(t, tree.database)
	_, err := db.ExecContext(t.Context(), "PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0;"+contactRows)
	check(t, err)
	before := snapshotFiles(t, tree.source)
	importer := accountimport.Importer{}

	result := must(importer.Import(t.Context(), tree.options()))(t)
	if result.Account.ACI != snapshotACI || result.Counts.Recipients != 2 || !result.Account.LinkedAt.IsZero() ||
		result.SourceFormat.SQLite != 31 || len(result.Excluded) != 10 {
		t.Fatal("publication result")
	}

	dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)

	entries := must(dir.Accounts())(t)
	if len(entries) != 1 || entries[0].ACI != snapshotACI {
		t.Fatal("registry")
	}

	data := must(dir.OpenAccount(t.Context(), snapshotACI, zerolog.Nop()))(t)

	device := must(data.Devices.DeviceByACI(t.Context(), uuid.MustParse(snapshotACI)))(t)
	if device.AccountRecord.GetReadReceipts() {
		t.Fatal("missed committed WAL")
	}

	check(t, data.Close())

	_, err = importer.Import(t.Context(), tree.options())
	if !errors.Is(err, store.ErrImportCollision) {
		t.Fatal("retry", err)
	}

	if !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
		t.Fatal("changed source")
	}
}

func TestAccountImportPublicationCollision(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"ACI", "PNI", snapshotNumberField, "unlinked", "orphan", "symlink"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)
			entry := store.AccountEntry{ACI: uuid.NewString(), PNI: uuid.NewString(), Number: "+12025550144", DeviceID: 3}

			switch name {
			case "ACI":
				entry.ACI = snapshotACI
			case "PNI":
				entry.PNI = snapshotPNI
			case snapshotNumberField:
				entry.Number = "+12025550111"
			case "unlinked":
				entry.ACI = snapshotACI
				entry.UnlinkedAt = time.Unix(1, 0).UTC()
			case "orphan":
				check(t, os.Mkdir(dir.AccountDir(snapshotACI), 0o700))
			case "symlink":
				check(t, os.Symlink(t.TempDir(), dir.AccountDir(snapshotACI)))
			}

			check(t, dir.PutAccount(entry))
			before := must(dir.Accounts())(t)

			_, err := (accountimport.Importer{}).Import(t.Context(), tree.options())
			if !errors.Is(err, store.ErrImportCollision) || !reflect.DeepEqual(before, must(dir.Accounts())(t)) {
				t.Fatal("collision", err)
			}
		})
	}
}

func TestAccountImportPublicationValidation(t *testing.T) {
	t.Parallel()

	for _, phase := range []string{"convert", finalPhase, changedPhase} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			before := snapshotFiles(t, tree.source)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			importer := accountimport.ImporterForTest(func(step string) {
				if step == phase {
					cancel()
				}

				if phase == changedPhase && step == finalPhase {
					check(t, os.WriteFile(tree.account, []byte("changed"), 0o600))
				}
			})

			_, err := importer.Import(ctx, tree.options())
			if phase == changedPhase {
				if !errors.Is(err, signal.ErrAccountImportSourceChanged) {
					t.Fatal(changedPhase, err)
				}
			} else if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
				t.Fatal("cancel", err)
			}

			dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)
			if len(must(dir.Accounts())(t)) != 0 {
				t.Fatal("published refused source")
			}
		})
	}
}

func TestAccountImportPublicationConcurrent(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)
	reached := make(chan struct{})
	release := make(chan struct{})
	result := make(chan error, 1)
	ctx := t.Context()

	importer := accountimport.ImporterForTest(func(step string) {
		if step == "publish" {
			close(reached)
			<-release
		}
	})
	go func() {
		_, err := importer.Import(ctx, tree.options())
		result <- err
	}()

	select {
	case <-reached:
	case err := <-result:
		t.Fatal("did not reach publication", err)
	}

	other := store.AccountEntry{ACI: uuid.NewString(), Number: "+12025550144", DeviceID: 3}
	err := dir.PutAccount(other)
	_, secondErr := (accountimport.Importer{}).Import(ctx, tree.options())

	close(release)
	check(t, err)
	check(t, secondErr)

	if !errors.Is(<-result, store.ErrImportCollision) {
		t.Fatal("second publication")
	}

	accounts := must(dir.Accounts())(t)
	if len(accounts) != 2 || accounts[0].ACI != other.ACI {
		t.Fatal("lost unrelated entry")
	}
}

//nolint:cyclop // Compare both sides of durable publication after abrupt process exit.
func TestAccountImportPublicationCrash(t *testing.T) {
	t.Parallel()

	if stage := os.Getenv("GOSIGNAL_CONVERTER_STOP"); stage != "" {
		importer := accountimport.ImporterForTest(func(step string) {
			if step == stage {
				os.Exit(17)
			}
		})
		_, err := importer.Import(t.Context(), signal.AccountImportOptions{
			SourceDir: os.Getenv("GOSIGNAL_CONVERTER_SOURCE"), DataDir: os.Getenv("GOSIGNAL_CONVERTER_TARGET"),
		})
		t.Fatal("missed crash point", err)
	}

	for _, stage := range []string{finalPhase, "published"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			before := snapshotFiles(t, tree.source)
			child := exec.CommandContext(t.Context(), must(os.Executable())(t), "-test.run=^TestAccountImportPublicationCrash$")

			child.Env = append(os.Environ(), "TMPDIR="+tree.workspace, "GOSIGNAL_CONVERTER_STOP="+stage,
				"GOSIGNAL_CONVERTER_SOURCE="+tree.source, "GOSIGNAL_CONVERTER_TARGET="+tree.destination)

			out, err := child.CombinedOutput()
			if child.ProcessState == nil || child.ProcessState.ExitCode() != 17 {
				t.Fatalf("crash: %v %s", err, out)
			}

			dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)

			entries := must(dir.Accounts())(t)
			if !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
				t.Fatal("source changed")
			}

			_, err = (accountimport.Importer{}).Import(t.Context(), tree.options())
			if stage == finalPhase {
				if len(entries) != 0 {
					t.Fatal("before intent published")
				}

				check(t, err)
			} else if len(entries) != 1 || !errors.Is(err, store.ErrImportCollision) {
				t.Fatal("lost committed account", err)
			}
		})
	}
}
