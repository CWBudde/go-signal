package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/cwbudde/go-signal/internal/app"
	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/cwbudde/go-signal/internal/signal/registration"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	errRegistrationOptions  = errors.New("invalid registration flags or configuration")
	errRegistrationSelector = errors.New("remove the global account selector for registration")
	errRegistrationFailed   = errors.New("registration incomplete")
	errRegistrationOutput   = errors.New("cannot display registration result")
	errRegistrationInput    = errors.New("private registration input unavailable")
)

// WithRegistrar replaces the registration service independently of the live client.
func WithRegistrar(registrar app.Registrar) Option {
	return func(opts *rootOptions) { opts.registrar = registrar }
}

type registrationOptions struct {
	voice, resend bool
	descriptors   map[signal.SecretKind]*int32
}

func newRegisterCmd(cfg *viper.Viper, registrar app.Registrar, printers *printerFactory) *cobra.Command {
	opts := &registrationOptions{}
	command := opts.command(
		"register", "Request a verification code by SMS or voice", cfg, registrar, printers, app.Register)
	flags := command.Flags()
	flags.BoolVar(&opts.voice, "voice", false, "request a voice call instead of SMS")
	flags.BoolVar(&opts.resend, "resend", false, "request another code after the cooldown")
	opts.descriptors = map[signal.SecretKind]*int32{
		signal.SecretCaptcha: flags.Int32("captcha-fd", -1, "read CAPTCHA from a file descriptor"),
	}

	return command
}

func newVerifyCmd(cfg *viper.Viper, registrar app.Registrar, printers *printerFactory) *cobra.Command {
	opts := &registrationOptions{}
	command := opts.command("verify", "Verify a code or resume primary device setup", cfg, registrar, printers, app.Verify)
	flags := command.Flags()
	opts.descriptors = map[signal.SecretKind]*int32{
		signal.SecretCode: flags.Int32("code-fd", -1, "read verification code from a file descriptor"),
		signal.SecretPIN:  flags.Int32("pin-fd", -1, "read registration lock PIN from a file descriptor"),
	}

	return command
}

type registrationAction func(
	context.Context, app.Registrar, signal.RegistrationRequest,
) (signal.RegistrationResult, error)

func (opts *registrationOptions) command(
	verb, short string, cfg *viper.Viper, registrar app.Registrar, printers *printerFactory, run registrationAction,
) *cobra.Command {
	command := &cobra.Command{
		Use: verb + " <number>", Short: short,
		Long: short + `. Use an E.164 number you control.
Registering a number already in use may displace another primary device.
Enter secrets only at the private terminal prompt or via a readable file descriptor.`,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			if !registrationSupported {
				return nil
			}

			config, _ := command.Flags().GetString("config")

			err := setup(cfg, config, true)
			if err != nil {
				return errRegistrationOptions
			}

			return nil
		},
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) != 1 {
				return app.ErrRegistrationNumber
			}

			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			err := opts.validate(command, cfg)
			if err != nil {
				return err
			}

			printer, err := printers.printer(command.OutOrStdout())
			if err != nil {
				return errRegistrationOptions
			}

			result, err := run(command.Context(), registrar, signal.RegistrationRequest{
				Number: args[0], DataDir: cfg.GetString("data-dir"), Voice: opts.voice, Resend: opts.resend,
				Read: func(ctx context.Context, kind signal.SecretKind) ([]byte, error) {
					fd := opts.descriptors[kind]
					if fd == nil {
						return nil, errRegistrationInput
					}

					return readRegistrationInput(ctx, command, kind, *fd)
				},
			})
			if result.Action != "" && printer.Registration(result) != nil {
				return errRegistrationOutput
			}

			return registrationStatus(registrar, result.Action, err)
		},
	}
	command.SetFlagErrorFunc(func(*cobra.Command, error) error { return errRegistrationOptions })

	return command
}

func registrationStatus(registrar app.Registrar, action string, err error) error {
	if err == nil && (action == signal.ActionCodeRequested || action == signal.ActionReady) {
		return nil
	}

	if errors.Is(err, app.ErrRegistrationNumber) {
		return app.ErrRegistrationNumber
	}
	// The production service maps all failures to public sentinels. An injected
	// registrar may include private data in its error, so never forward it.
	if _, trusted := registrar.(*registration.Service); trusted && err != nil {
		return fmt.Errorf("registration: %w", err)
	}

	return errRegistrationFailed
}

func (opts *registrationOptions) validate(command *cobra.Command, cfg *viper.Viper) error {
	_, env := os.LookupEnv(envPrefix + "_ACCOUNT")
	if env || command.Flags().Changed("account") || cfg.InConfig("account") || slices.Contains(cfg.AllKeys(), "account") {
		return errRegistrationSelector
	}

	for kind, fd := range opts.descriptors {
		if *fd < 0 && command.Flags().Changed(string(kind)+"-fd") {
			return errRegistrationOptions
		}
	}

	return nil
}
