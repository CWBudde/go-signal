//go:build linux && (cgo || libsignal_go)

package store_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cwbudde/go-signal/internal/store"
	"golang.org/x/sys/unix"
)

const (
	journalSession = "session"
	journalNumber  = "+12025550111"
)

func journalStart() *store.Pending {
	return &store.Pending{
		Version: 1, Environment: "production", Number: journalNumber, AttemptID: "attempt",
		Phase: store.PhaseStarting, Operation: store.OpStart,
	}
}

func journalPath(dir *store.Dir) string {
	return filepath.Join(dir.Path(), ".registrations", fmt.Sprintf("%x", sha256.Sum256([]byte(journalNumber))))
}

func journalOK(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func lockJournal(t *testing.T, dir *store.Dir) *store.Registration {
	t.Helper()

	journal, err := dir.LockRegistration(journalNumber)
	journalOK(t, err)
	t.Cleanup(func() { journalOK(t, journal.Close()) })

	return journal
}

func TestRegistrationJournal(t *testing.T) { //nolint:paralleltest // Fork inherits unrelated flocks.
	if path := os.Getenv("GO_SIGNAL_TEST_REGISTRATION_DIR"); path != "" {
		contestRegistration(t, path)
		return
	}

	dir := openDir(t, io.Discard)
	journal := lockJournal(t, dir)
	journalOK(t, journal.CheckFree())

	path := journalPath(dir)
	lock := filepath.Join(path, "lock")
	before, err := os.Stat(lock)
	journalOK(t, err)

	pending := journalStart()
	journalOK(t, journal.Save(pending))
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestRegistrationJournal$")

	child.Env = append(os.Environ(), "GO_SIGNAL_TEST_REGISTRATION_DIR="+dir.Path())
	journalOK(t, child.Start())

	pending.Phase, pending.Operation, pending.SessionID = store.PhaseSession, store.OpNone, journalSession
	zero := time.Unix(0, 0).UTC()
	pending.NextSMS = &zero
	journalOK(t, journal.Save(pending))
	journalOK(t, child.Wait())

	loaded, err := journal.Load()
	journalOK(t, err)

	if loaded.NextSMS == nil || !loaded.NextSMS.Equal(zero) || loaded.NextCall != nil {
		t.Fatal("lost deadline presence")
	}

	checkJournalModes(t, path, lock)
	putAccount(t, dir, store.AccountEntry{Number: journalNumber, ACI: testACI})

	if !errors.Is(journal.CheckFree(), store.ErrImportCollision) {
		t.Fatal("missed number collision")
	}

	journalOK(t, journal.Retire())

	_, err = dir.LockRegistration(journalNumber)
	if !errors.Is(err, store.ErrRegistrationBusy) {
		t.Fatal("lost lock")
	}

	journalOK(t, journal.Close())
	next := lockJournal(t, dir)
	loaded, err = next.Load()
	journalOK(t, err)
	after, err := os.Stat(lock)
	journalOK(t, err)

	if loaded != nil || !os.SameFile(before, after) {
		t.Fatal("lock lifetime")
	}
}

func TestRegistrationJournalCorrupt(t *testing.T) {
	t.Parallel()
	dir := openDir(t, io.Discard)
	journal := lockJournal(t, dir)
	journalOK(t, journal.Save(journalStart()))

	path := filepath.Join(journalPath(dir), "state.json")
	data, err := os.ReadFile(path)
	journalOK(t, err)

	raw := string(data)
	for _, bad := range []string{
		"{", raw + " {}", raw + strings.Repeat(" ", 1<<20),
		strings.Replace(raw, "production", "other", 1),
		strings.Replace(raw, journalNumber, "+12125550123", 1),
		strings.Replace(raw, `"version":1`, `"version":2`, 1),
	} {
		journalOK(t, os.WriteFile(path, []byte(bad), 0o600))

		_, err = journal.Load()
		if !errors.Is(err, store.ErrRegistrationState) {
			t.Fatal("accepted corrupt state")
		}
	}
}

func TestRegistrationJournalInterrupt(t *testing.T) {
	t.Parallel()

	for _, step := range []string{"registration-temp", "registration-rename", "registration-sync"} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			dir := openDir(t, io.Discard)
			journal := lockJournal(t, dir)
			pending := journalStart()
			journalOK(t, journal.Save(pending))
			pending.Phase, pending.Operation, pending.SessionID = store.PhaseSession, store.OpNone, journalSession

			dir.SetPublishHook(func(name string) error {
				if name == step {
					return io.ErrClosedPipe
				}

				return nil
			})

			if !errors.Is(journal.Save(pending), io.ErrClosedPipe) {
				t.Fatal("checkpoint failure ignored")
			}

			pending.Operation = store.OpSMS
			if journal.Save(pending) == nil {
				t.Fatal("progressed after checkpoint failure")
			}

			journalOK(t, journal.Close())
			loaded, err := lockJournal(t, dir).Load()
			journalOK(t, err)

			if (loaded.Phase == store.PhaseStarting) != (step == "registration-temp") {
				t.Fatal("torn checkpoint")
			}
		})
	}
}

func TestRegistrationJournalUnsafe(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"state symlink", "fifo", "permissions", "foreign", "hardlink"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := openDir(t, io.Discard)
			journal := lockJournal(t, dir)
			path := filepath.Join(journalPath(dir), "state.json")

			switch kind {
			case "state symlink":
				journalOK(t, os.Symlink(filepath.Join(dir.Path(), "absent"), path))
			case "fifo":
				journalOK(t, unix.Mkfifo(path, 0o600))
			case "permissions":
				journalOK(t, journal.Save(journalStart()))
				journalOK(t, os.Chmod(path, 0o644))
			case "hardlink":
				journalOK(t, os.Link(filepath.Join(journalPath(dir), "lock"), path))
			case "foreign":
				journalOK(t, journal.Save(journalStart()))
				foreignRegistration(t, path)
			}

			_, err := journal.Load()
			if err == nil {
				t.Fatal("unsafe state")
			}

			if journal.Retire() == nil || journal.Save(journalStart()) == nil {
				t.Fatal("unsafe removal or replacement")
			}
		})
	}
}

func TestRegistrationJournalTransitions(t *testing.T) {
	t.Parallel()
	journal := lockJournal(t, openDir(t, io.Discard))
	pending := journalStart()
	journalOK(t, journal.Save(pending))
	pending.Phase, pending.Operation, pending.SessionID = store.PhaseSession, store.OpNone, journalSession
	journalOK(t, journal.Save(pending))
	pending.Phase = store.PhaseVerified
	journalOK(t, journal.Save(pending))
	pending.Operation, pending.Material = store.OpCreate, []byte("original")
	journalOK(t, journal.Save(pending))

	pending.Material = []byte("changed")
	if journal.Save(pending) == nil {
		t.Fatal("changed keys")
	}

	pending.Material = []byte("original")

	pending.Operation = store.OpNone
	if journal.Save(pending) == nil {
		t.Fatal("cleared ambiguous creation")
	}

	pending.Phase = store.PhaseLocked
	journalOK(t, journal.Save(pending))
	pending.Operation = store.OpRestore
	journalOK(t, journal.Save(pending))
	pending.Operation, pending.Phase, pending.Material = store.OpNone, store.PhaseRecovered, []byte("recovered")
	journalOK(t, journal.Save(pending))
	pending.Operation = store.OpCreate
	journalOK(t, journal.Save(pending))
	pending.Phase, pending.Operation = store.PhaseAccepted, store.OpNone
	pending.ACI, pending.PNI, pending.DeviceID = testACI, secondACI, 1
	journalOK(t, journal.Save(pending))
	pending.PublicationToken = strings.Repeat("a", 32)
	journalOK(t, journal.Save(pending))
	pending.Phase, pending.Operation = store.PhasePublished, store.OpSetup
	journalOK(t, journal.Save(pending))
}

func checkJournalModes(t *testing.T, path, lock string) {
	t.Helper()

	if perm(t, path) != 0o700 || perm(t, filepath.Dir(path)) != 0o700 ||
		perm(t, lock) != 0o600 || perm(t, filepath.Join(path, "state.json")) != 0o600 {
		t.Fatal("permissions")
	}
}

func contestRegistration(t *testing.T, path string) {
	t.Helper()

	dir, err := store.OpenDir(path, slog.Default())
	journalOK(t, err)

	_, err = dir.LockRegistration(journalNumber)
	if !errors.Is(err, store.ErrRegistrationBusy) {
		t.Fatalf("contest lock: %v", err)
	}
}

func foreignRegistration(t *testing.T, path string) {
	t.Helper()

	err := os.Chown(path, os.Geteuid()+1, -1)
	if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EINVAL) {
		t.Skip("requires chown privilege")
	}

	journalOK(t, err)
}

func TestRegistrationJournalRetirement(t *testing.T) {
	t.Parallel()
	dir := openDir(t, io.Discard)
	journal := lockJournal(t, dir)
	pending := journalStart()
	journalOK(t, journal.Save(pending))
	pending.Phase, pending.Operation, pending.SessionID = store.PhaseVerified, store.OpNone, journalSession
	journalOK(t, journal.Save(pending))
	pending.Operation, pending.Material = store.OpCreate, []byte("original")
	journal = preserveJournal(t, dir, journal, pending)
	pending.Phase, pending.Operation = store.PhaseAccepted, store.OpNone
	pending.ACI, pending.PNI, pending.DeviceID = testACI, secondACI, 1
	journal = preserveJournal(t, dir, journal, pending)
	pending.PublicationToken = strings.Repeat("a", 32)
	journal = preserveJournal(t, dir, journal, pending)
	pending.Phase = store.PhasePublished
	journal = preserveJournal(t, dir, journal, pending)
	pending.Operation = store.OpSetup
	journal = preserveJournal(t, dir, journal, pending)
	pending.Phase, pending.Operation = store.PhaseReady, store.OpNone

	pending.PublicationToken = strings.Repeat("b", 32)
	if !errors.Is(journal.Save(pending), store.ErrRegistrationState) {
		t.Fatal("changed publication generation")
	}

	pending.PublicationToken = strings.Repeat("a", 32)
	journalOK(t, journal.Save(pending))
	journalOK(t, journal.Close())
	journal = lockJournal(t, dir)
	journalOK(t, journal.Retire())
	journalOK(t, journal.Close())
	loaded, err := lockJournal(t, dir).Load()
	journalOK(t, err)

	if loaded != nil {
		t.Fatal("ready checkpoint survived retirement")
	}
}

func preserveJournal(t *testing.T, dir *store.Dir, journal *store.Registration,
	pending *store.Pending,
) *store.Registration {
	t.Helper()
	journalOK(t, journal.Save(pending))

	if !errors.Is(journal.Retire(), store.ErrRegistrationState) {
		t.Fatalf("retired %s/%s", pending.Phase, pending.Operation)
	}

	journalOK(t, journal.Close())
	journal = lockJournal(t, dir)
	loaded, err := journal.Load()
	journalOK(t, err)

	if loaded == nil || loaded.Phase != pending.Phase || loaded.Operation != pending.Operation ||
		loaded.PublicationToken != pending.PublicationToken {
		t.Fatal("lost pending checkpoint")
	}

	ready := *pending

	ready.Phase, ready.Operation = store.PhaseReady, store.OpNone
	if pending.Operation != store.OpSetup && !errors.Is(journal.Save(&ready), store.ErrRegistrationState) {
		t.Fatal("skipped setup")
	}

	return journal
}

func TestRegistrationJournalOwner(t *testing.T) {
	t.Parallel()

	for _, directory := range []bool{false, true} {
		info := unix.Stat_t{Uid: uint32(os.Geteuid()), Mode: unix.S_IFREG | 0o600, Nlink: 1}
		if directory {
			info.Mode = unix.S_IFDIR | 0o700
		}

		if !store.PrivateRegistrationPath(&info, directory) {
			t.Fatal("rejected owner")
		}

		info.Uid++
		if store.PrivateRegistrationPath(&info, directory) {
			t.Fatal("accepted foreign owner")
		}
	}
}

func TestRegistrationJournalRejection(t *testing.T) {
	t.Parallel()
	j := lockJournal(t, openDir(t, io.Discard))
	p := journalStart()
	journalOK(t, j.Save(p))
	p.Phase, p.SessionID, p.Operation = store.PhaseVerified, journalSession, store.OpNone
	p.Material = []byte("keys")
	journalOK(t, j.Save(p))

	p.Phase, p.Rejection = store.PhaseRejected, store.RejectDenied
	if !errors.Is(j.Save(p), store.ErrRegistrationState) {
		t.Fatal("rejected without intent")
	}

	p.Phase, p.Operation, p.Rejection = store.PhaseVerified, store.OpCreate, ""
	journalOK(t, j.Save(p))

	p.Phase, p.Operation, p.Rejection = store.PhaseRejected, store.OpNone, "unknown"
	if !errors.Is(j.Save(p), store.ErrRegistrationState) {
		t.Fatal("unknown rejection")
	}

	p.Rejection = store.RejectDenied
	journalOK(t, j.Save(p))

	p.Phase, p.Operation, p.Rejection = store.PhaseVerified, store.OpCreate, ""
	if !errors.Is(j.Save(p), store.ErrRegistrationState) {
		t.Fatal("replayed after rejection")
	}
}
