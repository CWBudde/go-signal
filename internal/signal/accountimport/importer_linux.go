//go:build linux && (cgo || libsignal_go)

package accountimport

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/store"
	"github.com/rs/zerolog"
	"golang.org/x/sys/unix"
)

// Import validates a private copy and publishes a new account. A nonzero
// result survives a cleanup error once publication has completed.
func (imp Importer) Import(ctx context.Context, opts signal.AccountImportOptions,
) (_ signal.AccountImportResult, err error) {
	snap, err := openSnapshotWithOptions(ctx, opts, snapshotOptions{limits: defaultSnapshotLimits(), step: imp.step})
	if err != nil {
		return signal.AccountImportResult{}, err
	}
	defer func() { err = errors.Join(err, snap.Close()) }()

	source, err := snap.openSource(ctx)
	if err != nil {
		return signal.AccountImportResult{}, err
	}

	defer func() { err = errors.Join(err, source.Close()) }()

	err = source.validate(ctx, snap)
	if err != nil {
		return signal.AccountImportResult{}, err
	}

	snap.options.notify("before destination")

	var pins sourceTree
	defer func() { err = errors.Join(err, pins.close()) }()

	return snap.publish(ctx, source, &pins)
}

func (snap *snapshot) publish(ctx context.Context, source *sourceDB, pins *sourceTree,
) (_ signal.AccountImportResult, err error) {
	dir, err := snap.openDestination(ctx, pins)
	if err != nil {
		return signal.AccountImportResult{}, fmt.Errorf("open import destination: %w", err)
	}

	attempt, err := dir.BeginImport()
	if err != nil {
		return signal.AccountImportResult{}, fmt.Errorf("stage account: %w", err)
	}
	defer func() { err = errors.Join(err, attempt.Close()) }()

	entry := snap.entry()

	var counts signal.AccountImportCounts

	err = attempt.Build(ctx, entry.ACI, func(tx context.Context, target *store.Store) error {
		snap.options.notify("convert")

		var buildErr error

		counts, buildErr = convert(tx, target, source, snap)

		return buildErr
	}, zerolog.Nop())
	if err != nil {
		return signal.AccountImportResult{}, fmt.Errorf("build account: %w", err)
	}

	err = source.Close()
	if err != nil {
		return signal.AccountImportResult{}, err
	}

	err = snap.Revalidate(ctx)
	if err != nil {
		return signal.AccountImportResult{}, err
	}

	snap.options.notify("publish")

	err = attempt.PublishChecked(entry, func() error {
		snap.options.notify("final")

		validationErr := snap.Revalidate(ctx)
		if validationErr != nil {
			return validationErr
		}

		return pins.revalidateBindings(ctx)
	})
	if err != nil {
		return signal.AccountImportResult{}, fmt.Errorf("publish account: %w", err)
	}

	snap.options.notify("published")

	return importResult(entry, counts), nil
}

func importResult(entry store.AccountEntry, counts signal.AccountImportCounts) signal.AccountImportResult {
	return signal.AccountImportResult{
		Account: signal.Account{Number: entry.Number, ACI: entry.ACI, PNI: entry.PNI, DeviceID: entry.DeviceID},
		Counts:  counts, SourceFormat: signal.AccountImportFormat{
			Registry:    sourceRegistryVersion,
			AccountJSON: sourceAccountVersion, SQLite: sourceSQLiteVersion,
		},
		Excluded: []string{
			"attachments", "avatars", "cdsi-tokens", "endorsements", "message-history", "outbound-sharing",
			"source-only-metadata", "stickers", "storage-cache", "unsupported-preferences",
		},
	}
}

func (snap *snapshot) entry() store.AccountEntry {
	account := snap.account

	return store.AccountEntry{
		Number: *account.Number, DeviceID: int(*account.DeviceID),
		ACI: strings.ToLower(*account.ACI.ServiceID),
		PNI: strings.ToLower(strings.TrimPrefix(*account.PNI.ServiceID, "PNI:")),
	}
}

// Pin the resolved ancestor before creation. Keep all registry operations
// relative to the held directory even if its pathname changes during Build.
func (snap *snapshot) openDestination(ctx context.Context, pins *sourceTree) (*store.Dir, error) {
	err := snap.revalidatePaths(ctx)
	if err != nil {
		return nil, err
	}

	ancestor, missing, err := destinationAncestor(snap.destination.resolved)
	if err != nil {
		return nil, err
	}

	parent, err := pins.absoluteDirectory(ctx, ancestor)
	if err != nil {
		return nil, err
	}

	for _, name := range slices.Backward(missing) {
		err = snap.checkPins(ctx, pins)
		if err != nil {
			return nil, err
		}

		err = createComponent(int(parent.Fd()), name)
		if err != nil {
			return nil, importError("destination creation", signal.ErrInvalidAccountImport)
		}

		parent, err = pins.directory(parent, name)
		if err != nil {
			return nil, err
		}
	}

	err = snap.checkPins(ctx, pins)
	if err != nil {
		return nil, err
	}

	dir, err := store.OpenDir(fmt.Sprintf("/proc/self/fd/%d", parent.Fd()), slog.New(slog.DiscardHandler))
	if err != nil {
		return nil, fmt.Errorf("open bound directory: %w", err)
	}

	return dir, nil
}

func (snap *snapshot) checkPins(ctx context.Context, pins *sourceTree) error {
	err := snap.revalidatePaths(ctx)
	if err != nil {
		return err
	}

	return pins.revalidateBindings(ctx)
}

func createComponent(parent int, name string) error {
	err := unix.Mkdirat(parent, name, snapshotDirectoryMode)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("create directory: %w", err)
	}

	return nil
}
