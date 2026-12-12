//go:build linux && (cgo || libsignal_go)

package accountimport_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/accountimport"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"golang.org/x/sys/unix"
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

func TestAccountImportPublicationControlLinks(t *testing.T) {
	t.Parallel()

	const registry = "accounts.json"
	for _, name := range []string{
		".removed", ".imports", ".imports/0123456789abcdef0123456789abcdef",
		"accounts.lock", registry,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			excluded := tree.source + "/excluded"
			check(t, os.Mkdir(excluded, 0o700))
			check(t, os.WriteFile(excluded+"/keep", []byte("keep"), 0o600))
			before := snapshotFiles(t, tree.source)
			link := tree.destination + "/" + name
			check(t, os.MkdirAll(filepath.Dir(link), 0o700))
			check(t, os.Symlink(excluded, link))

			_, err := (accountimport.Importer{}).Import(t.Context(), tree.options())
			if !errors.Is(err, signal.ErrInvalidAccountImport) || !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
				t.Fatal("unsafe control link", err)
			}
		})
	}
}

func TestAccountImportPublicationRebound(t *testing.T) {
	t.Parallel()
	tree := conversionTree(t)
	parent := t.TempDir() + "/parent"
	check(t, os.Mkdir(parent, 0o700))
	tree.destination = parent + "/missing/nested"
	before := snapshotFiles(t, tree.source)
	importer := accountimport.ImporterForTest(func(step string) {
		if step == "before destination" {
			check(t, os.Rename(parent, parent+".old"))
			check(t, os.Symlink(tree.source, parent))
		}
	})

	_, err := importer.Import(t.Context(), tree.options())
	if !errors.Is(err, signal.ErrAccountImportSourceChanged) || !reflect.DeepEqual(before, snapshotFiles(t, tree.source)) {
		t.Fatal("destination redirected into source", err)
	}
}

// Observe the publishing process opening the registry lock after the first
// hash, while this test holds the lock. Only the under-lock check can see
// the newly created sidecar or pending message.
func TestAccountImportPublicationWaiting(t *testing.T) {
	t.Parallel()

	for _, name := range []string{snapshotWAL, snapshotCacheMessage} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := conversionTree(t)
			dir := must(store.OpenDir(tree.destination, slog.New(slog.DiscardHandler)))(t)

			lock := must(os.OpenFile(filepath.Join(tree.destination, "accounts.lock"), os.O_CREATE|os.O_RDWR, 0o600))(t)
			defer func() { check(t, lock.Close()) }()

			watching := must(unix.InotifyInit1(unix.IN_CLOEXEC))(t)
			defer func() { check(t, unix.Close(watching)) }()

			reached := make(chan struct{})
			release := make(chan struct{})
			importer := accountimport.ImporterForTest(func(step string) {
				if step == "publish" {
					close(reached)
					<-release
				}
			})
			done := make(chan error, 1)

			go func() { _, err := importer.Import(t.Context(), tree.options()); done <- err }()

			select {
			case <-reached:
			case err := <-done:
				t.Fatal(err)
			}

			check(t, unix.Flock(int(lock.Fd()), unix.LOCK_EX))
			_, err := unix.InotifyAddWatch(watching, lock.Name(), unix.IN_OPEN)

			close(release)
			check(t, err)

			events := []unix.PollFd{{Fd: int32(watching), Events: unix.POLLIN}}
			if must(unix.Poll(events, 1000))(t) != 1 {
				t.Fatal("no registry lock attempt")
			}

			path := tree.database + "-wal"
			if name == snapshotCacheMessage {
				path = filepath.Join(filepath.Dir(tree.database), "msg-cache", "message")
				check(t, os.MkdirAll(filepath.Dir(path), 0o700))
			}

			check(t, os.WriteFile(path, []byte("late"), 0o600))
			check(t, unix.Flock(int(lock.Fd()), unix.LOCK_UN))

			err = <-done
			if !errors.Is(err, signal.ErrAccountImportSourceChanged) || len(must(dir.Accounts())(t)) != 0 {
				t.Fatal("missed source change", err)
			}
		})
	}
}
