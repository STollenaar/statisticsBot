package database

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stollenaar/statisticsbot/internal/util"
)

// Needs a writable DUCKDB_PATH, and EXT_DIR pointing at a directory holding the
// quack and httpfs extensions, or it skips:
//
//	go run ./tools/duckdb-ext /tmp/duckdb-ext quack httpfs
//	EXT_DIR=/tmp/duckdb-ext DUCKDB_PATH=$(mktemp -d) go test ./internal/database/

const quackTestToken = "0123456789abcdef-test-token"

// attach runs one SQL statement through the DuckDB CLI against the served
// database, returning combined output.
func attach(t *testing.T, listen, sql string) (string, error) {
	t.Helper()
	cli, err := exec.LookPath("duckdb")
	if err != nil {
		t.Skip("no duckdb CLI to attach with")
	}
	script := fmt.Sprintf(
		"ATTACH '%s' AS sb (TOKEN '%s', DISABLE_SSL true);\nUSE sb;\n%s\n", listen, quackTestToken, sql)
	cmd := exec.Command(cli, "-no-agent", "-c", script)
	cmd.Env = append(os.Environ(), "AI_AGENT=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestQuackServerIsReadOnly(t *testing.T) {
	const listen = "quack:localhost:19494"

	if err := SaveSummaryInvocation("quack-1", "g", "c", "2h", "[]"); err != nil {
		t.Fatal(err)
	}

	util.ConfigFile.DUCKDB_EXTENSION_DIRECTORY = os.Getenv("EXT_DIR")
	if err := StartQuackServer(QuackConfig{
		Listen:       listen,
		Token:        quackTestToken,
		DisableSSL:   true,
		ExtensionDir: os.Getenv("EXT_DIR"),
	}); err != nil {
		t.Skipf("quack server would not start: %v", err)
	}
	t.Cleanup(func() { duckdbClient.Exec(`CALL quack_stop(?)`, listen) })

	// A read must work and see the row this process wrote.
	out, err := attach(t, listen, "SELECT count(*) AS n FROM summary_invocations;")
	if err != nil {
		t.Fatalf("select over quack failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "1") {
		t.Errorf("select did not return the written row:\n%s", out)
	}

	// Every one of these must be refused by the authorization hook.
	//
	// Only statements that reach the server can be tested this way. A client
	// runs the rest against its own in-memory database, where it has its own
	// file access: COPY ... TO writes to the client's disk (of rows it may
	// already SELECT), read_csv and getenv read the client's machine, and
	// INSTALL loads into the client's session. None of that is the server's to
	// refuse, and asserting on it only tests the CLI.
	for _, statement := range []string{
		"DELETE FROM summary_invocations;",
		"INSERT INTO summary_invocations (id, guild_id, channel_id, unit, messages_json) VALUES ('x','g','c','1h','[]');",
		"UPDATE summary_invocations SET status = 'nope';",
		"DROP TABLE summary_invocations;",
		"CREATE TABLE sneaky(x INT);",
		"SET enable_external_access = true;",
	} {
		out, err := attach(t, listen, statement)
		if err == nil && !strings.Contains(strings.ToLower(out), "error") {
			t.Errorf("ACCEPTED a statement it should refuse: %s\n%s", statement, out)
		}
	}

	// The row count must be unchanged after all of that.
	var n int
	if err := duckdbClient.QueryRow(`SELECT count(*) FROM summary_invocations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("table has %d rows after the refused statements, want 1", n)
	}

	// The bot's own connection must still be able to write and to export, the
	// latter being what the backup does after file access is locked down.
	if err := SaveSummaryInvocation("quack-2", "g", "c", "2h", "[]"); err != nil {
		t.Errorf("the bot can no longer write: %v", err)
	}
	export, err := os.MkdirTemp(util.ConfigFile.DUCKDB_PATH, "export-")
	if err != nil {
		t.Fatal(err)
	}
	if err := ExportSnapshot(export + "/snap"); err != nil {
		t.Errorf("the backup can no longer export after the lockdown: %v", err)
	}
}

// The deployed configuration: all interfaces with TLS on, which is what
// terraform sets. Exercises the paths the localhost test skips —
// allow_other_hostname, certificate generation, and the home directory beside
// the database that keeps the fingerprint stable across restarts.
func TestQuackServerWithTLS(t *testing.T) {
	const listen = "quack:0.0.0.0:19495"

	if err := StartQuackServer(QuackConfig{
		Listen:       listen,
		Token:        quackTestToken,
		ExtensionDir: os.Getenv("EXT_DIR"),
	}); err != nil {
		t.Skipf("quack server would not start: %v", err)
	}
	t.Cleanup(func() { duckdbClient.Exec(`CALL quack_stop(?)`, listen) })

	var fingerprint any
	if err := duckdbClient.QueryRow(
		`SELECT info FROM quack_server_list() WHERE listen_uri = ?`, listen).Scan(&fingerprint); err != nil {
		t.Fatalf("the server is not listening: %v", err)
	}
	t.Logf("server info: %v", fingerprint)

	// The certificate has to live on the volume, or every restart would hand
	// clients a new fingerprint to pin.
	home := filepath.Join(util.ConfigFile.DUCKDB_PATH, "quack")
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("no home directory beside the database: %v", err)
	}
	if len(entries) == 0 {
		t.Errorf("%s is empty; the certificate is not being kept", home)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	t.Logf("kept in %s: %v", home, names)
}
