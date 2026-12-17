package database

import (
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/stollenaar/statisticsbot/internal/util"
)

// A read-only DuckDB server for outside tools, over DuckDB's quack protocol.
//
// Only one process can hold the database file — a second one cannot open it
// even read-only while the bot runs, which is why the backup has to export
// through this connection rather than from a sidecar. The same constraint makes
// ad-hoc querying impossible without stopping the bot. So the bot serves the
// database itself: clients attach over the network and see live data, including
// whatever the backfills have just written.
//
// Quack has no read-only mode of its own: a client may run anything the bot's
// own connection could, which here includes DELETE over a million messages.
// Three things narrow that down, and all three are in place before the listener
// accepts anything:
//
//   - an authorization hook that admits only SELECTs and bare transaction
//     control, rejecting writes, DDL, COPY, SET, ATTACH, INSTALL/LOAD, PRAGMA,
//     CALL, the file readers and the server's own functions;
//   - DuckDB's external file access, switched off once the server is up, so a
//     query that slips past the hook still cannot reach a file;
//   - the token.

// quackExtensions are the extensions the server needs: quack itself, and
// httpfs for the crypto it serves TLS with. The Dockerfile installs the same
// list at build time, so the container never fetches code at runtime — keep the
// two in step.
var quackExtensions = []string{"quack", "httpfs"}

// quackAuthzName is the authorization macro's name.
const quackAuthzName = "sb_quack_read_only"

// quackReadOnlyMacro is the authorization hook. DuckDB calls it with every
// query a client sends and refuses the query unless it returns true.
//
// A query is admitted when it is bare transaction control, which clients send
// around their reads, or when json_serialize_sql can parse it as a SELECT —
// INSERT, UPDATE, DDL, COPY, SET, ATTACH, INSTALL and PRAGMA all fail that —
// and it calls none of the functions that change state or read outside the
// database, and does not read a quoted file name as a table (FROM '/etc/passwd').
//
// Anything it cannot evaluate counts as rejected.
const quackReadOnlyMacro = `CREATE OR REPLACE MACRO ` + quackAuthzName + `(sid, query) AS (
  coalesce(
    regexp_full_match(trim(query), '(begin( transaction)?|commit|rollback|abort|end)\s*;?', 'i')
    OR (
      trim(query) <> ''
      AND json_extract_string(json_serialize_sql(query), '$.error') = 'false'
      AND NOT regexp_matches(lower(query),
        '(nextval|setval|currval|quack_\w*|read_\w*|\w*_scan|query|query_table|glob|sniff_csv|parquet_\w*|getenv|checkpoint|force_checkpoint|enable_\w*|disable_\w*|duckdb_secrets|which_secret|load_\w*|install_\w*)\s*\(')
      AND NOT regexp_matches(query, '(from|join)\s+''', 'i')
    ),
    false))`

// quackWriteAuthz admits every query. Write mode's only protection is the token
// and the disabled file access.
const quackWriteAuthz = "quack_nop_authorization"

// quackMinTokenLength is the shortest token the server will start with. The
// port is reachable from anywhere the service is, and the token is the only
// thing in front of a guild's entire message history.
const quackMinTokenLength = 16

// QuackConfig is where and how the server listens.
type QuackConfig struct {
	// Listen is a quack URI: quack:localhost:9494 for this machine only, or
	// quack:0.0.0.0:9494 to accept from outside the pod.
	Listen string
	// Token is the shared secret clients pass as TOKEN.
	Token string
	// DisableSSL serves plain HTTP on a non-local address. Only for behind a
	// TLS proxy, or a kubectl port-forward.
	DisableSSL bool
	// ExtensionDir is where the quack extension is installed; empty uses
	// DuckDB's default and downloads it on first use.
	ExtensionDir string
	// AllowWrites drops the read-only filter, so whoever holds the token can
	// run any SQL, for a one-off import. File access stays off. The read-only
	// filter is reinstalled on every start, so this cannot persist by accident.
	AllowWrites bool
}

// QuackConfigFromEnv builds the config the bot runs with. Returns ok=false when
// QUACK_LISTEN is unset, which is how the server stays off by default.
func QuackConfigFromEnv() (QuackConfig, bool, error) {
	if util.ConfigFile.QUACK_LISTEN == "" {
		return QuackConfig{}, false, nil
	}
	token, err := util.GetQuackToken()
	if err != nil {
		return QuackConfig{}, true, fmt.Errorf("failed to read the quack token: %w", err)
	}
	return QuackConfig{
		Listen:       util.ConfigFile.QUACK_LISTEN,
		Token:        token,
		DisableSSL:   strings.EqualFold(util.ConfigFile.QUACK_DISABLE_SSL, "true"),
		ExtensionDir: util.ConfigFile.DUCKDB_EXTENSION_DIRECTORY,
		AllowWrites:  strings.EqualFold(util.ConfigFile.QUACK_ALLOW_WRITES, "true"),
	}, true, nil
}

// StartQuackServer loads the extensions, installs the authorization hook and
// only then starts listening, in that order, so no client can connect before
// the hook is in place. The server runs in the background of this process until
// it exits.
func StartQuackServer(c QuackConfig) error {
	if duckdbClient == nil {
		return fmt.Errorf("no database")
	}
	if len(c.Token) < quackMinTokenLength {
		return fmt.Errorf("the quack token must be at least %d characters", quackMinTokenLength)
	}
	if !strings.HasPrefix(c.Listen, "quack:") {
		return fmt.Errorf("QUACK_LISTEN must be a quack URI such as quack:0.0.0.0:9494, got %q", c.Listen)
	}

	if c.ExtensionDir != "" {
		if _, err := duckdbClient.Exec(`SET GLOBAL extension_directory = ?`, c.ExtensionDir); err != nil {
			return fmt.Errorf("extension directory: %w", err)
		}
	}
	for _, ext := range quackExtensions {
		if _, err := duckdbClient.Exec(`LOAD ` + ext); err != nil {
			// Outside the image, which ships them, fetch them once.
			if ierr := installQuackExtension(ext); ierr != nil {
				return fmt.Errorf("load %s: %w; install: %w", ext, err, ierr)
			}
		}
	}

	// The server keeps its generated TLS key and certificate under DuckDB's
	// home directory. The container's user has none, so use a folder beside the
	// database: writable, and kept across restarts, so the fingerprint clients
	// pin stays the same.
	home := filepath.Join(util.ConfigFile.DUCKDB_PATH, "quack")
	if err := os.MkdirAll(home, 0o700); err != nil {
		return fmt.Errorf("home directory: %w", err)
	}
	if _, err := duckdbClient.Exec(`SET GLOBAL home_directory = ?`, home); err != nil {
		return fmt.Errorf("home directory: %w", err)
	}

	// Always recreated, so a write-mode session that replaced it is undone by
	// the next read-only start.
	if _, err := duckdbClient.Exec(quackReadOnlyMacro); err != nil {
		return fmt.Errorf("read-only macro: %w", err)
	}
	authz := quackAuthzName
	if c.AllowWrites {
		authz = quackWriteAuthz
	}
	if _, err := duckdbClient.Exec(`SET GLOBAL quack_authorization_function = '` + authz + `'`); err != nil {
		return fmt.Errorf("authorization hook: %w", err)
	}
	// Read back rather than trusting the SET: serving without the hook would
	// hand every token holder a writable database.
	var set string
	if err := duckdbClient.QueryRow(`SELECT current_setting('quack_authorization_function')`).Scan(&set); err != nil {
		return fmt.Errorf("authorization hook not in place: %w; not serving", err)
	}
	if set != authz {
		return fmt.Errorf("authorization hook not in place (%q); not serving", set)
	}

	opts := ", token = ?"
	if !quackLocal(c.Listen) {
		opts += ", allow_other_hostname = true"
	}
	if c.DisableSSL {
		opts += ", disable_ssl = true"
	}
	var uri, url, tok any
	if err := duckdbClient.QueryRow(`SELECT * FROM quack_serve(?`+opts+`)`, c.Listen, c.Token).Scan(&uri, &url, &tok); err != nil {
		return fmt.Errorf("quack_serve: %w", err)
	}

	// Starting the server reads DuckDB's secrets directory, so file access can
	// only go off now. Once off, no query in this process can touch a file
	// other than the database and its spill directory, and it cannot be turned
	// back on while the process runs.
	if err := lockFileAccess(); err != nil {
		if _, stopErr := duckdbClient.Exec(`CALL quack_stop(?)`, c.Listen); stopErr != nil {
			slog.Error("failed to stop the quack server after locking down file access failed",
				slog.Any("err", stopErr))
		}
		return fmt.Errorf("turning file access off: %w; server stopped", err)
	}

	if c.AllowWrites {
		slog.Warn("quack server ACCEPTS WRITES: anyone with the token can change or drop data; turn QUACK_ALLOW_WRITES off after the import",
			slog.Any("uri", uri), slog.Any("url", url))
	} else {
		slog.Info("read-only quack server listening", slog.Any("uri", uri), slog.Any("url", url))
	}
	logQuackServers()
	return nil
}

// installQuackExtension fetches an extension and loads it, for running outside
// the image.
func installQuackExtension(ext string) error {
	if _, err := duckdbClient.Exec(`INSTALL ` + ext); err != nil {
		return err
	}
	_, err := duckdbClient.Exec(`LOAD ` + ext)
	return err
}

// logQuackServers logs what quack_server_list reports, which includes the TLS
// certificate fingerprint a client needs in order to pin it.
func logQuackServers() {
	rows, err := duckdbClient.Query(`SELECT * FROM quack_server_list()`)
	if err != nil {
		slog.Error("quack server list", slog.Any("err", err))
		return
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		slog.Error("quack server list", slog.Any("err", err))
		return
	}
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			continue
		}
		attrs := make([]any, 0, len(columns))
		for i, column := range columns {
			attrs = append(attrs, slog.Any(column, values[i]))
		}
		slog.Info("quack server", attrs...)
	}
	if err := rows.Err(); err != nil {
		slog.Error("quack server list", slog.Any("err", err))
	}
}

// lockFileAccess turns DuckDB's file access off for the rest of the process,
// keeping only the directories this process genuinely writes to.
//
// Two of those, and the second is the reason this differs from a plain "off":
// the spill directory, so a large query can still fall back to disk, and
// DUCKDB_PATH, because the backup runs EXPORT DATABASE into a staging directory
// there. Switching file access off without that would leave the bot running and
// quietly break every backup, which is a worse outcome than the narrower
// exposure of allowing the directory the database already lives in.
//
// Client queries are not the thing being trusted here: the authorization hook
// rejects read_csv, the *_scan family and FROM '<path>' before any of this, and
// what remains reachable under DUCKDB_PATH is the database the client is
// already querying plus whatever a backup is mid-way through writing.
func lockFileAccess() error {
	// Already locked, so there is nothing to do and nothing that can be done:
	// DuckDB refuses to change allowed_directories once external access is off,
	// so re-running the steps below would fail and take the server down with
	// it. Reached when a second server starts in the same process.
	var locked bool
	if err := duckdbClient.QueryRow(`SELECT NOT current_setting('enable_external_access')`).Scan(&locked); err != nil {
		return err
	}
	if locked {
		return nil
	}

	allowed := []string{}
	var temp string
	if err := duckdbClient.QueryRow(`SELECT current_setting('temp_directory')`).Scan(&temp); err != nil {
		return err
	}
	if temp != "" {
		allowed = append(allowed, temp)
	}
	if util.ConfigFile.DUCKDB_PATH != "" {
		allowed = append(allowed, util.ConfigFile.DUCKDB_PATH)
	}
	if len(allowed) > 0 {
		// Built as a list literal rather than bound, because a bound parameter
		// cannot stand in for a list element here.
		quoted := make([]string, len(allowed))
		for i, dir := range allowed {
			quoted[i] = "'" + strings.ReplaceAll(dir, "'", "''") + "'"
		}
		if _, err := duckdbClient.Exec(
			`SET GLOBAL allowed_directories = [` + strings.Join(quoted, ", ") + `]`); err != nil {
			return fmt.Errorf("allowed_directories: %w", err)
		}
	}
	if _, err := duckdbClient.Exec(`SET GLOBAL enable_external_access = false`); err != nil {
		return err
	}
	var on bool
	if err := duckdbClient.QueryRow(`SELECT current_setting('enable_external_access')`).Scan(&on); err != nil {
		return fmt.Errorf("still on: %w", err)
	}
	if on {
		return fmt.Errorf("still on")
	}
	return nil
}

// quackLocal reports whether a quack URI listens on the loopback interface
// only.
func quackLocal(uri string) bool {
	host := strings.TrimPrefix(strings.TrimPrefix(uri, "quack:"), "//")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
