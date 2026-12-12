//go:build !linux || (!cgo && !libsignal_go)

package store

func (*Dir) LockRegistration(string) (*Registration, error) { return nil, ErrRegistrationUnsupported }

func (*Registration) read() ([]byte, error) { return nil, ErrRegistrationUnsupported }
func (*Registration) write([]byte) error    { return ErrRegistrationUnsupported }
func (*Registration) remove() error         { return ErrRegistrationUnsupported }
