// Package tenant is the one place where a statement on user-owned tables gets
// its user. Request handlers and job tools never hold a *sql.DB; they hold a
// tenant.DB, which binds its user ID as parameter ?1 of every statement and
// refuses a statement that does not constrain user_id by that parameter.
//
// The check is on the statement text, so it is a safety net and not a proof: it
// stops the forgotten WHERE clause, the common way one account reads another's
// rows. The cross-user tests of each service are the proof.
package tenant

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrUnscoped is returned for a statement that is not tied to the user.
var ErrUnscoped = errors.New("tenant: statement does not constrain user_id by ?1")

var (
	// user_id = ?1 anywhere: a WHERE or JOIN condition, or an upsert target.
	scopedCondition = regexp.MustCompile(`(?i)\buser_id\s*=\s*\?1\b`)
	// INSERT INTO t (user_id, ...) VALUES (?1, ...): user_id first, bound to ?1.
	scopedInsert = regexp.MustCompile(`(?is)^\s*INSERT\s+(?:OR\s+\w+\s+)?INTO\s+\w+\s*\(\s*user_id\s*,[^)]*\)\s*VALUES\s*\(\s*\?1\s*,`)
	// A ? without a number would shift every later argument by one.
	bareParameter = regexp.MustCompile(`\?(?:[^0-9]|$)`)
)

func check(query string) error {
	if bareParameter.MatchString(query) {
		return fmt.Errorf("tenant: use numbered parameters (?1 is the user): %w", ErrUnscoped)
	}
	// One statement per call: a second one after ";" would escape the check.
	if rest := strings.TrimRight(query, " \t\r\n;"); strings.Contains(rest, ";") {
		return fmt.Errorf("tenant: one statement per call: %w", ErrUnscoped)
	}
	if scopedCondition.MatchString(query) || scopedInsert.MatchString(query) {
		return nil
	}
	return ErrUnscoped
}

type conn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// DB is a database handle that can only reach one user's rows.
type DB struct {
	conn   conn
	db     *sql.DB // nil inside a transaction
	userID int64
}

// Scope returns the handle for userID.
func Scope(db *sql.DB, userID int64) DB {
	return DB{conn: db, db: db, userID: userID}
}

// UserID is the user every statement is bound to.
func (d DB) UserID() int64 { return d.userID }

func (d DB) args(args []any) []any {
	return append([]any{d.userID}, args...)
}

// Exec runs a statement. args bind to ?2, ?3, ...; ?1 is the user.
func (d DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := check(query); err != nil {
		return nil, err
	}
	return d.conn.ExecContext(ctx, query, d.args(args)...)
}

// Query runs a statement that returns rows. Close the rows before issuing
// another statement (see sqlitedb.Open).
func (d DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := check(query); err != nil {
		return nil, err
	}
	return d.conn.QueryContext(ctx, query, d.args(args)...)
}

// Row is the result of QueryRow; Scan returns the scoping error, if any.
type Row struct {
	row *sql.Row
	err error
}

func (r Row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	return r.row.Scan(dest...)
}

// QueryRow runs a statement that returns at most one row.
func (d DB) QueryRow(ctx context.Context, query string, args ...any) Row {
	if err := check(query); err != nil {
		return Row{err: err}
	}
	return Row{row: d.conn.QueryRowContext(ctx, query, d.args(args)...)}
}

// Tx runs fn in a transaction bound to the same user. fn must use only the
// handle it is given. The transaction commits when fn returns nil.
func (d DB) Tx(ctx context.Context, fn func(tx DB) error) error {
	if d.db == nil {
		return errors.New("tenant: nested transaction")
	}
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(DB{conn: tx, userID: d.userID}); err != nil {
		return err
	}
	return tx.Commit()
}
