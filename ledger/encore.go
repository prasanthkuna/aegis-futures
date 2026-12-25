package ledger

import (
	"context"

	"encore.dev/storage/sqldb"
)

type encoreSQL struct{ db *sqldb.Database }

// New wraps an Encore database.
func New(db *sqldb.Database) *Store {
	return &Store{db: encoreSQL{db: db}}
}

func (e encoreSQL) Exec(ctx context.Context, query string, args ...any) error {
	_, err := e.db.Exec(ctx, query, args...)
	return err
}

type encoreRows struct{ rows *sqldb.Rows }

func (r encoreRows) Next() bool             { return r.rows.Next() }
func (r encoreRows) Scan(dest ...any) error { return r.rows.Scan(dest...) }
func (r encoreRows) Close() error {
	r.rows.Close()
	return r.rows.Err()
}
func (r encoreRows) Err() error { return r.rows.Err() }

func (e encoreSQL) Query(ctx context.Context, query string, args ...any) (Rows, error) {
	rows, err := e.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return encoreRows{rows: rows}, nil
}

func (e encoreSQL) QueryRow(ctx context.Context, query string, args ...any) Row {
	return e.db.QueryRow(ctx, query, args...)
}

type encoreTx struct{ tx *sqldb.Tx }

func (e encoreSQL) Begin(ctx context.Context) (TxSQL, error) {
	tx, err := e.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return encoreTx{tx: tx}, nil
}

func (t encoreTx) Exec(ctx context.Context, query string, args ...any) error {
	_, err := t.tx.Exec(ctx, query, args...)
	return err
}

func (t encoreTx) QueryRow(ctx context.Context, query string, args ...any) Row {
	return t.tx.QueryRow(ctx, query, args...)
}

func (t encoreTx) Commit() error   { return t.tx.Commit() }
func (t encoreTx) Rollback() error { return t.tx.Rollback() }
