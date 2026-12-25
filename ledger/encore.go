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
