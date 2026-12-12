//go:build linux && (cgo || libsignal_go)

package cmd_test

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cwbudde/go-signal/cmd"
	"github.com/cwbudde/go-signal/internal/store"
)

const importMarker = "do-not-print-fixture-secret"

func importCheck(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func commandSnapshot(t *testing.T, mutation string) string {
	t.Helper()
	source := t.TempDir()
	data := filepath.Join(source, "data")

	const basename = "synthetic-linked"

	directory := filepath.Join(data, basename+".d")
	importCheck(t, os.MkdirAll(directory, 0o700))

	fixture := func(name string) string {
		t.Helper()

		raw, err := os.ReadFile(filepath.Join("..", "internal", "signal", "accountimport", "testdata", "java-0.103.0", name))
		importCheck(t, err)

		return string(raw)
	}
	registry := fixture("accounts.json")
	doc := strings.Replace(fixture("account.json"), "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"ICEiIyQlJicoKSorLC0uLzAxMjM0NTY3ODk6Ozw9Pj8=", 1)

	switch mutation {
	case "path":
		registry = strings.Replace(registry, basename, "../"+importMarker, 1)
	case formatJSON:
		doc += importMarker
	}

	importCheck(t, os.WriteFile(filepath.Join(data, "accounts.json"), []byte(registry), 0o600))
	importCheck(t, os.WriteFile(filepath.Join(data, basename), []byte(doc), 0o600))

	driver := "sqlite"
	if slices.Contains(sql.Drivers(), "sqlite3") {
		driver = "sqlite3"
	}

	database, err := sql.Open(driver, filepath.Join(directory, "account.db"))

	importCheck(t, err)
	defer func() { importCheck(t, database.Close()) }()

	for _, statement := range []string{
		fixture("schema.sql"), fixture("rows.sql"),
		"INSERT INTO key_value(key,value) VALUES('retry-failed-messages',0)",
	} {
		_, err = database.ExecContext(t.Context(), statement)
		importCheck(t, err)
	}

	switch mutation {
	case "sql":
		_, err = database.ExecContext(t.Context(), "UPDATE identity SET address=?", importMarker)
	case "protobuf":
		_, err = database.ExecContext(t.Context(), "UPDATE session SET record=?", []byte(importMarker))
	}

	importCheck(t, err)

	return source
}

func executeRealImport(t *testing.T, source, dest string, out io.Writer) error {
	t.Helper()
	root := cmd.NewRootCmd(noLiveClient(t))
	root.SetOut(out)
	root.SetErr(os.Stderr)
	root.SetArgs([]string{
		avatarConfigFlag, daemonConfigFile(t, ""), dataDirFlag, dest, "--verbose", accountCmd,
		importVerb, sourceFlag, source,
	})

	return root.ExecuteContext(t.Context()) //nolint:wrapcheck // test observes the command error
}

func TestAccountImportOutputFailure(t *testing.T) {
	t.Parallel()
	source, dest := commandSnapshot(t, ""), t.TempDir()

	err := executeRealImport(t, source, dest, acceptFailingWriter{err: io.ErrClosedPipe})
	if !errors.Is(err, io.ErrClosedPipe) || !strings.Contains(err.Error(), "account show") {
		t.Fatal(err)
	}

	err = executeRealImport(t, source, dest, io.Discard)
	if !errors.Is(err, store.ErrImportCollision) {
		t.Fatal("retry replaced import", err)
	}
}

func TestAccountImportDiagnostics(t *testing.T) {
	t.Parallel()

	const key = "GOSIGNAL_TEST_IMPORT_DIAGNOSTIC"
	if mutation := os.Getenv(key); mutation != "" {
		err := executeRealImport(t, commandSnapshot(t, mutation), t.TempDir(), os.Stdout)
		if err == nil {
			t.Fatal("accepted malformed input")
		}

		t.Log(err)

		return
	}

	binary, err := os.Executable()
	importCheck(t, err)

	for _, mutation := range []string{"path", formatJSON, "sql", "protobuf"} {
		child := exec.CommandContext(t.Context(), binary, "-test.run=^TestAccountImportDiagnostics$", "-test.v")

		child.Env = append(os.Environ(), key+"="+mutation)
		out, err := child.CombinedOutput()
		importCheck(t, err)

		if bytes.Contains(out, []byte(importMarker)) || !bytes.Contains(out, []byte("account import")) {
			t.Fatalf("%s leaked a secret or failed to exercise import", mutation)
		}
	}
}
