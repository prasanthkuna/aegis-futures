package ledger

import (
	"context"
	"database/sql"
)

// SQL is the persistence surface used by Store. Production wraps Encore sqldb;
// integration tests wrap a real Postgres *sql.DB.
type SQL interface {
	Exec(ctx context.Context, query string, args ...any) error
	Query(ctx context.Context, query string, args ...any) (Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) Row
}

// TxSQL is a transactional persistence surface used for atomic close accounting.
type TxSQL interface {
	Exec(ctx context.Context, query string, args ...any) error
	QueryRow(ctx context.Context, query string, args ...any) Row
	Commit() error
	Rollback() error
}

// Beginner is implemented by SQL backends that can open a transaction.
type Beginner interface {
	Begin(ctx context.Context) (TxSQL, error)
}

type Rows interface {
	Next() bool
	Scan(dest ...any) error
	Close() error
	Err() error
}

type Row interface {
	Scan(dest ...any) error
}

type stdSQL struct{ db *sql.DB }

func SQLFromStdlib(db *sql.DB) SQL { return stdSQL{db: db} }

func (s stdSQL) Exec(ctx context.Context, query string, args ...any) error {
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

type stdRows struct{ rows *sql.Rows }

func (r stdRows) Next() bool             { return r.rows.Next() }
func (r stdRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }
func (r stdRows) Close() error           { return r.rows.Close() }
func (r stdRows) Err() error             { return r.rows.Err() }

func (s stdSQL) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return stdRows{rows: rows}, nil
}

func (s stdSQL) QueryRow(ctx context.Context, query string, args ...any) Row {
	return s.db.QueryRowContext(ctx, query, args...)
}

type stdTx struct{ tx *sql.Tx }

func (s stdSQL) Begin(ctx context.Context) (TxSQL, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return stdTx{tx: tx}, nil
}

func (t stdTx) Exec(ctx context.Context, query string, args ...any) error {
	_, err := t.tx.ExecContext(ctx, query, args...)
	return err
}

func (t stdTx) QueryRow(ctx context.Context, query string, args ...any) Row {
	return t.tx.QueryRowContext(ctx, query, args...)
}

func (t stdTx) Commit() error   { return t.tx.Commit() }
func (t stdTx) Rollback() error { return t.tx.Rollback() }
