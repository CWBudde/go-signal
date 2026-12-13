//go:build linux && (cgo || libsignal_go)

package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"

	"golang.org/x/sys/unix"
)

const (
	registrationState = "state.json"
	registrationTemp  = "state.tmp"
)

var registrationNumber = regexp.MustCompile(`^\+[1-9][0-9]{1,14}$`)

// All children are single components relative to previously checked handles.
// Nonblocking opens let us reject FIFOs without waiting for another process.
func privateOpen(parent int, name string, flags int) (*os.File, error) {
	mode := uint32(0)
	if flags&unix.O_CREAT != 0 {
		mode = filePerm
	}

	descriptor, err := unix.Openat(parent, name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_NOCTTY, mode)
	if err != nil {
		return nil, fmt.Errorf("open registration path: %w", err)
	}

	file := os.NewFile(uintptr(descriptor), name)

	var info unix.Stat_t

	err = unix.Fstat(descriptor, &info)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("stat registration path: %w", err), file.Close())
	}

	if !privateRegistrationPath(&info, flags&unix.O_DIRECTORY != 0) {
		return nil, errors.Join(ErrRegistrationState, file.Close())
	}

	return file, nil
}

func privateRegistrationPath(info *unix.Stat_t, directory bool) bool {
	if int(info.Uid) != os.Geteuid() {
		return false
	}

	if directory {
		return info.Mode == unix.S_IFDIR|dirPerm
	}

	return info.Mode == unix.S_IFREG|filePerm && info.Nlink == 1
}

func registrationChild(parent *os.File, name string) (*os.File, error) {
	descriptor := int(parent.Fd())

	err := unix.Mkdirat(descriptor, name, dirPerm)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, fmt.Errorf("create registration directory: %w", err)
	}

	err = parent.Sync()
	if err != nil {
		return nil, fmt.Errorf("sync registration directory: %w", err)
	}

	return privateOpen(descriptor, name, unix.O_DIRECTORY)
}

func (d *Dir) registrationFolder(number string) (*os.File, error) {
	root, err := privateOpen(unix.AT_FDCWD, d.path, unix.O_DIRECTORY)
	if err != nil {
		return nil, err
	}

	parent, err := registrationChild(root, ".registrations")

	err = errors.Join(err, root.Close())
	if err != nil {
		if parent != nil {
			err = errors.Join(err, parent.Close())
		}

		return nil, err
	}

	folder, err := registrationChild(parent, fmt.Sprintf("%x", sha256.Sum256([]byte(number))))

	err = errors.Join(err, parent.Close())
	if err != nil && folder != nil {
		return nil, errors.Join(err, folder.Close())
	}

	return folder, err
}

// LockRegistration acquires the number lock without holding the registry lock.
func (d *Dir) LockRegistration(number string) (*Registration, error) {
	if !registrationNumber.MatchString(number) {
		return nil, ErrRegistrationState
	}

	folder, err := d.registrationFolder(number)
	if err != nil {
		return nil, err
	}

	lock, err := privateOpen(int(folder.Fd()), lockFile, unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, errors.Join(err, folder.Close())
	}

	journal := &Registration{dir: d, number: number, folder: folder, lock: lock}

	err = tryLock(lock)
	if errors.Is(err, errWouldBlock) {
		err = ErrRegistrationBusy
	}

	if err == nil {
		err = journal.probe()
	}

	if err != nil {
		return nil, errors.Join(err, journal.Close())
	}

	return journal, nil
}

// probe also discards a private temp file left by a crashed writer. Only
// state.json is authoritative, even if the temp file is fully synced.
func (j *Registration) probe() error {
	descriptor := int(j.folder.Fd())

	token, err := newToken()
	if err != nil {
		return err
	}

	file, err := privateOpen(descriptor, registrationTemp, unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return err
	}

	err = errors.Join(file.Truncate(0), file.Sync(), file.Close())
	if err != nil {
		return err
	}

	// Cross into the publication directory to verify that both trees share
	// a filesystem. Only the empty probe can ever leave the journal.
	root, err := privateOpen(unix.AT_FDCWD, j.dir.path, unix.O_DIRECTORY)
	if err != nil {
		return err
	}

	target := ".registration-probe-" + token

	err = unix.Renameat2(descriptor, registrationTemp, int(root.Fd()), target, unix.RENAME_NOREPLACE)
	if err != nil {
		return errors.Join(fmt.Errorf("probe registration publication: %w", err), root.Close())
	}

	return errors.Join(unix.Unlinkat(int(root.Fd()), target, 0), root.Sync(), root.Close(), j.folder.Sync())
}

func (j *Registration) read() ([]byte, error) {
	file, err := privateOpen(int(j.folder.Fd()), registrationState, unix.O_RDONLY)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}

	if err != nil {
		return nil, err
	}

	data, err := io.ReadAll(io.LimitReader(file, maxPendingSize+1))

	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, err
	}

	if len(data) > maxPendingSize {
		return nil, ErrRegistrationState
	}

	return data, nil
}

func (j *Registration) write(data []byte) error {
	descriptor := int(j.folder.Fd())

	file, err := privateOpen(descriptor, registrationTemp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL)
	if err != nil {
		return err
	}

	_, err = file.Write(data)

	err = errors.Join(err, file.Sync(), file.Close())
	if err == nil {
		err = j.dir.step("registration-temp")
	}

	if err != nil {
		return errors.Join(err, unix.Unlinkat(descriptor, registrationTemp, 0))
	}

	err = unix.Renameat(descriptor, registrationTemp, descriptor, registrationState)
	if err != nil {
		return errors.Join(err, unix.Unlinkat(descriptor, registrationTemp, 0))
	}

	err = j.dir.step("registration-rename")
	if err != nil {
		return err
	}

	err = j.folder.Sync()
	if err != nil {
		return fmt.Errorf("sync checkpoint: %w", err)
	}

	return j.dir.step("registration-sync")
}

func (j *Registration) remove() error {
	err := unix.Unlinkat(int(j.folder.Fd()), registrationState, 0)
	if err != nil {
		return fmt.Errorf("retire registration: %w", err)
	}

	err = j.folder.Sync()
	if err != nil {
		return fmt.Errorf("sync retirement: %w", err)
	}

	return nil
}
