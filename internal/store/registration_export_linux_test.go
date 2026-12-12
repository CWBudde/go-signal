//go:build linux && (cgo || libsignal_go)

package store //nolint:testpackage // Expose the Linux stat predicate only in tests.

import "golang.org/x/sys/unix"

func PrivateRegistrationPath(info *unix.Stat_t, directory bool) bool {
	return privateRegistrationPath(info, directory)
}
