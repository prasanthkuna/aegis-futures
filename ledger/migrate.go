package ledger

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

const schemaLockKey int64 = 872314001
const TestDBLockKey int64 = 872314002
const DemoAccountLockKey int64 = 872314003

// HoldAdvisoryLock takes a session-level advisory lock on a dedicated connection.
func HoldAdvisoryLock(ctx context.Context, db *sql.DB, key int64) (*sql.Conn, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

// ReleaseAdvisoryLock unlocks and closes the dedicated lock connection.
func ReleaseAdvisoryLock(conn *sql.Conn, key int64) {
	if conn == nil {
		return
	}
	_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
	_ = conn.Close()
}

// MigrationFiles is the ordered Encore migration list applied by integration tests.
var MigrationFiles = []string{
	"1_schema.up.sql",
	"2_phase1.up.sql",
	"3_lock_live_profile.up.sql",
	"4_phase1_blockers.up.sql",
	"5_phase1_edge.up.sql",
	"6_p0_safety.up.sql",
	"7_account_identity.up.sql",
	"8_polar_signals.up.sql",
}

// ApplyMigrations serializes schema bootstrap with a Postgres advisory lock so
// concurrent package test runs cannot collide on CREATE TABLE / CREATE INDEX.
func ApplyMigrations(ctx context.Context, db *sql.DB, dir string) error {
	if db == nil {
		return fmt.Errorf("nil postgres handle")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, schemaLockKey); err != nil {
		return fmt.Errorf("schema advisory lock: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, schemaLockKey)
	}()
	for _, name := range MigrationFiles {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if _, err := conn.ExecContext(ctx, string(body)); err != nil {
			return fmt.Errorf("apply %s: %w", name, err)
		}
	}
	return nil
}
