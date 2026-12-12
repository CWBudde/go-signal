package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cwbudde/go-signal/cmd"
	"github.com/cwbudde/go-signal/internal/signal"
)

const (
	importVerb   = "import"
	sourceFlag   = "--source-dir"
	selectorFlag = "--source-account"
	importSource = "stopped-snapshot"
)

type importProbe struct {
	calls int
	opts  signal.AccountImportOptions
}

func (probe *importProbe) Import(ctx context.Context, opts signal.AccountImportOptions,
) (signal.AccountImportResult, error) {
	probe.calls++
	probe.opts = opts

	if ctx.Err() != nil {
		return signal.AccountImportResult{}, ctx.Err() //nolint:wrapcheck // test probe
	}

	return signal.AccountImportResult{
		Account: *testAccount(),
		Counts: signal.AccountImportCounts{
			Identities: 1, Sessions: 2, PreKeys: 3, SignedPreKeys: 4, KyberPreKeys: 5,
			LastResortKyberPreKeys: 1, Recipients: 6, Groups: 7, ChatTimers: 8,
		},
		SourceFormat: signal.AccountImportFormat{Registry: 2, AccountJSON: 11, SQLite: 31},
		Excluded: []string{
			"attachments", "avatars", "cdsi-tokens", "endorsements", "message-history", "outbound-sharing",
			"source-only-metadata", "stickers", "storage-cache", "unsupported-preferences",
		},
	}, nil
}

func noLiveClient(t *testing.T) cmd.Option {
	t.Helper()

	return cmd.WithClientFactory(func(context.Context, signal.Options) (signal.Client, error) {
		t.Error("import opened live client")
		return nil, signal.ErrNotLinked
	})
}

func runImport(t *testing.T, ctx context.Context, config string, probe *importProbe, args ...string) (string, error) {
	t.Helper()

	var out bytes.Buffer

	//nolint:contextcheck // ExecuteContext supplies the context to Cobra.
	root := cmd.NewRootCmd(noLiveClient(t), cmd.WithAccountImporter(probe))
	root.SetOut(&out)
	root.SetArgs(append([]string{avatarConfigFlag, daemonConfigFile(t, config), accountCmd, importVerb}, args...))
	err := root.ExecuteContext(ctx)

	return out.String(), err
}

//nolint:cyclop // Exercise parsing and cancellation at the offline boundary.
func TestAccountImportCommand(t *testing.T) {
	t.Parallel()

	for _, format := range []string{formatPlain, formatJSON} {
		probe := &importProbe{}

		out, err := runImport(t, t.Context(), "data-dir: config\n", probe, sourceFlag, importSource,
			selectorFlag, testAccount().Number, dataDirFlag, "destination", "--output", format)
		if err != nil {
			t.Fatal(err)
		}

		if probe.calls != 1 || probe.opts.SourceAccount != testAccount().Number ||
			probe.opts.SourceDir != importSource || probe.opts.DataDir != "destination" {
			t.Fatal("incorrect forwarding")
		}

		golden(t, "account_import_"+format, out)
	}

	probe := &importProbe{}
	for _, args := range [][]string{nil, {sourceFlag, importSource, "arg"}, {sourceFlag, importSource, "--account="}} {
		_, err := runImport(t, t.Context(), "", probe, args...)
		if err == nil || probe.calls != 0 {
			t.Fatal("accepted invalid flags")
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := runImport(t, ctx, "", probe, sourceFlag, importSource)
	if !errors.Is(err, context.Canceled) || probe.calls != 1 {
		t.Fatal("cancellation", err)
	}
}

//nolint:cyclop // Verify the three configuration layers in order.
func TestAccountImportConfiguration(t *testing.T) {
	const cfg = "data-dir: from-config\noutput: json\n"

	probe := &importProbe{}

	out, err := runImport(t, t.Context(), cfg, probe, sourceFlag, importSource)
	if err != nil || probe.opts.DataDir != "from-config" || !strings.HasPrefix(out, "{") {
		t.Fatal("config", err)
	}

	t.Setenv("GOSIGNAL_DATA_DIR", "from-env")
	t.Setenv("GOSIGNAL_OUTPUT", formatPlain)

	out, err = runImport(t, t.Context(), cfg, probe, sourceFlag, importSource)
	if err != nil || probe.opts.DataDir != "from-env" || strings.HasPrefix(out, "{") {
		t.Fatal("env", err)
	}

	out, err = runImport(t, t.Context(), cfg, probe, sourceFlag, importSource, dataDirFlag, "flag", "-o", formatJSON)
	if err != nil || probe.opts.DataDir != "flag" || !strings.HasPrefix(out, "{") {
		t.Fatal("flag", err)
	}

	probe = &importProbe{}

	for _, config := range []string{"account: selected", "account: ''", ""} {
		if config == "" {
			t.Setenv("GOSIGNAL_ACCOUNT", "")
		}

		_, err = runImport(t, t.Context(), config, probe, sourceFlag, importSource)
		if err == nil || !strings.Contains(err.Error(), selectorFlag) || probe.calls != 0 {
			t.Fatal("account selection", err)
		}
	}
}
