package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/cwbudde/go-signal/internal/app"
	"github.com/cwbudde/go-signal/internal/signal"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var errImportSelector = errors.New("use --source-account instead of --account for account import")

// WithAccountImporter replaces the offline converter independently of live clients.
func WithAccountImporter(importer app.AccountImporter) Option {
	return func(opts *rootOptions) { opts.importer = importer }
}

func newAccountImportCmd(cfg *viper.Viper, importer app.AccountImporter, printers *printerFactory) *cobra.Command {
	var opts signal.AccountImportOptions

	command := &cobra.Command{
		Use:   "import --source-dir <snapshot> [--source-account <number-or-ACI>]",
		Short: "Import a stopped signal-cli linked account offline (Linux)",
		Long: `Import a complete, stopped signal-cli snapshot into a new account under --data-dir.
Stop signal-cli, its daemon and timers before copying the source, including SQLite
sidecars. Keep the original client stopped after switching. Never run both copies.
Import does not contact Signal or replace existing accounts.`,
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			_, env := os.LookupEnv(envPrefix + "_ACCOUNT")
			if command.Flags().Changed("account") || env || cfg.InConfig("account") {
				return errImportSelector
			}

			printer, err := printers.printer(command.OutOrStdout())
			if err != nil {
				return err
			}

			opts.DataDir = cfg.GetString("data-dir")

			result, err := app.ImportAccount(command.Context(), importer, opts)
			if err == nil {
				err = printer.AccountImport(result)
			}

			if err != nil && result.Account.ACI != "" {
				return fmt.Errorf("account published locally, inspect it with account show: %w", err)
			}

			return err //nolint:wrapcheck // command boundary preserves the original error
		},
	}
	command.Flags().StringVar(&opts.SourceDir, "source-dir", "", "stopped snapshot root containing data/accounts.json")
	command.Flags().StringVar(&opts.SourceAccount, "source-account", "", "source E.164 number or ACI")
	cobra.CheckErr(command.MarkFlagRequired("source-dir"))

	return command
}
