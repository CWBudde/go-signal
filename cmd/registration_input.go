//go:build linux && (cgo || libsignal_go)

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const registrationSupported = true

func readRegistrationInput(
	ctx context.Context, command *cobra.Command, kind signal.SecretKind, descriptor int32,
) ([]byte, error) {
	if ctx.Err() != nil {
		return nil, fmt.Errorf("private input: %w", ctx.Err())
	}

	if descriptor < 0 {
		file, ok := command.InOrStdin().(*os.File)
		if !ok || !term.IsTerminal(int(file.Fd())) {
			return nil, errRegistrationInput
		}

		descriptor = int32(file.Fd())
	}

	// A write-only pipe can wait forever for POLLIN. Check the borrowed
	// descriptor before polling or changing terminal settings.
	flags, err := unix.FcntlInt(uintptr(descriptor), unix.F_GETFL, 0)
	if err != nil || flags&unix.O_ACCMODE == unix.O_WRONLY || flags&unix.O_PATH != 0 {
		return nil, errRegistrationInput
	}

	if term.IsTerminal(int(descriptor)) {
		return readRegistrationTerminal(ctx, command, kind, int(descriptor))
	}

	return readRegistrationLine(ctx, int(descriptor), 0)
}

//nolint:nonamedreturns // A failed terminal restore must discard the returned secret.
func readRegistrationTerminal(
	ctx context.Context, command *cobra.Command, kind signal.SecretKind, descriptor int,
) (line []byte, err error) {
	original, err := unix.IoctlGetTermios(descriptor, unix.TCGETS)
	if err != nil {
		return nil, errRegistrationInput
	}
	// Noncanonical mode avoids the kernel's 4096-byte line truncation. Keep
	// signal generation enabled so SIGINT cancels the command normally.
	private := *original
	private.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON
	private.Cc[unix.VMIN] = 1
	private.Cc[unix.VTIME] = 0

	if unix.IoctlSetTermios(descriptor, unix.TCSETS, &private) != nil {
		return nil, errRegistrationInput
	}

	defer func() {
		if unix.IoctlSetTermios(descriptor, unix.TCSETS, original) != nil {
			line, err = nil, errRegistrationInput
		}

		fmt.Fprintln(command.ErrOrStderr())
	}()

	prompts := map[signal.SecretKind]string{
		signal.SecretCode: "Verification code", signal.SecretPIN: "Registration lock PIN", signal.SecretCaptcha: "CAPTCHA",
	}

	_, err = fmt.Fprintf(command.ErrOrStderr(), "%s: ", prompts[kind])
	if err != nil {
		return nil, errRegistrationInput
	}

	return readRegistrationLine(ctx, descriptor, original.Cc[unix.VERASE])
}

// Poll the borrowed descriptor and read one byte at a time. A buffered reader
// could consume the PIN following a code on the same pipe.
func readRegistrationLine(ctx context.Context, descriptor int, erase byte) ([]byte, error) {
	const limit = 64 << 10

	var line []byte

	for {
		value, err := registrationByte(ctx, descriptor)
		if errors.Is(err, io.EOF) && len(line) > 0 && len(line) <= limit {
			return line, nil
		}

		if err != nil {
			return nil, err
		}

		if value == '\n' {
			return bytes.TrimSuffix(line, []byte{'\r'}), nil
		}

		line, err = editRegistrationLine(line, value, erase, limit)
		if err != nil {
			return nil, err
		}
	}
}

func editRegistrationLine(line []byte, value, erase byte, limit int) ([]byte, error) {
	// Linux uses zero to disable VERASE. Pipes always pass zero.
	if erase != 0 && value == erase {
		_, size := utf8.DecodeLastRune(line)
		return line[:len(line)-size], nil
	}

	if len(line) > limit || len(line) == limit && value != '\r' {
		return nil, errRegistrationInput
	}

	return append(line, value), nil
}

func registrationByte(ctx context.Context, descriptor int) (byte, error) {
	const pollMilliseconds = 50

	events := []unix.PollFd{{Fd: int32(descriptor), Events: unix.POLLIN}}

	var buf [1]byte

	for ctx.Err() == nil {
		count, err := unix.Poll(events, pollMilliseconds)
		if errors.Is(err, unix.EINTR) || err == nil && count == 0 {
			continue
		}

		if err != nil {
			return 0, errRegistrationInput
		}

		n, err := unix.Read(descriptor, buf[:])
		if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
			continue
		}

		if err != nil {
			return 0, errRegistrationInput
		}

		if n == 0 {
			return 0, io.EOF
		}

		return buf[0], nil
	}

	return 0, fmt.Errorf("private input: %w", ctx.Err())
}
