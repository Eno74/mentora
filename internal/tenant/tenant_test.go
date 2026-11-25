package tenant

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"harness/internal/sqlitedb"
)

func open(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sqlitedb.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, body TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	return db
}

func bodies(t *testing.T, d DB) []string {
	t.Helper()
	rows, err := d.Query(context.Background(), `SELECT body FROM notes WHERE user_id = ?1 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			t.Fatal(err)
		}
		out = append(out, body)
	}
	return out
}

func TestStatementsReachOnlyTheScopedUsersRows(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	alice, bob := Scope(db, 1), Scope(db, 2)
	for _, w := range []struct {
		d    DB
		body string
	}{{alice, "alice-1"}, {alice, "alice-2"}, {bob, "bob-1"}} {
		if _, err := w.d.Exec(ctx, `INSERT INTO notes (user_id, body) VALUES (?1, ?2)`, w.body); err != nil {
			t.Fatal(err)
		}
	}
	if got := bodies(t, bob); len(got) != 1 || got[0] != "bob-1" {
		t.Fatalf("bob reads %v", got)
	}

	// Bob names Alice's row by its ID: nothing matches.
	var aliceID int64
	if err := alice.QueryRow(ctx, `SELECT id FROM notes WHERE user_id = ?1 AND body = ?2`, "alice-1").Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	var body string
	if err := bob.QueryRow(ctx, `SELECT body FROM notes WHERE user_id = ?1 AND id = ?2`, aliceID).Scan(&body); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("bob read alice's row: body=%q err=%v", body, err)
	}
	for _, stmt := range []string{`UPDATE notes SET body = 'defaced' WHERE user_id = ?1 AND id = ?2`, `DELETE FROM notes WHERE user_id = ?1 AND id = ?2`} {
		res, err := bob.Exec(ctx, stmt, aliceID)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 0 {
			t.Fatalf("%s changed %d of alice's rows", stmt, n)
		}
	}
	if got := bodies(t, alice); len(got) != 2 || got[0] != "alice-1" {
		t.Fatalf("alice's rows after bob's attempts: %v", got)
	}
}

func TestStatementWithoutTheUserConstraintIsRefused(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	d := Scope(db, 1)
	if _, err := d.Exec(ctx, `INSERT INTO notes (user_id, body) VALUES (?1, ?2)`, "mine"); err != nil {
		t.Fatal(err)
	}
	refused := []string{
		`SELECT body FROM notes`,
		`SELECT body FROM notes WHERE id = ?2`,
		`SELECT body FROM notes WHERE user_id = ?2`,               // the user ID taken from an argument
		`SELECT body FROM notes WHERE user_id = ?10`,              // not parameter 1
		`SELECT body FROM notes WHERE user_id = ? AND id = ?`,     // unnumbered parameters
		`SELECT body FROM notes WHERE user_id != ?1`,              // everyone else's rows
		`DELETE FROM notes`,                                       //
		`UPDATE notes SET body = 'x' WHERE id = ?2`,               //
		`INSERT INTO notes (body, user_id) VALUES (?2, 99)`,       // a literal owner
		`INSERT INTO notes (user_id, body) VALUES (?2, ?3)`,       // owner from an argument
		`DELETE FROM notes WHERE user_id = ?1; DELETE FROM notes`, // a second statement
	}
	for _, stmt := range refused {
		if _, err := d.Exec(ctx, stmt, 1, 2, 3, 4, 5, 6, 7, 8, 9); !errors.Is(err, ErrUnscoped) {
			t.Errorf("Exec accepted %q (err=%v)", stmt, err)
		}
		if rows, err := d.Query(ctx, stmt, 1, 2, 3, 4, 5, 6, 7, 8, 9); !errors.Is(err, ErrUnscoped) {
			if rows != nil {
				rows.Close()
			}
			t.Errorf("Query accepted %q (err=%v)", stmt, err)
		}
		var sink any
		if err := d.QueryRow(ctx, stmt, 1, 2, 3, 4, 5, 6, 7, 8, 9).Scan(&sink); !errors.Is(err, ErrUnscoped) {
			t.Errorf("QueryRow accepted %q (err=%v)", stmt, err)
		}
	}
	if got := bodies(t, d); len(got) != 1 {
		t.Fatalf("a refused statement still ran: rows=%v", got)
	}
}

func TestTxIsBoundToTheSameUserAndRollsBackOnError(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	d := Scope(db, 1)
	failed := errors.New("second step failed")
	err := d.Tx(ctx, func(tx DB) error {
		if tx.UserID() != 1 {
			t.Errorf("tx user = %d", tx.UserID())
		}
		if _, err := tx.Exec(ctx, `INSERT INTO notes (user_id, body) VALUES (?1, ?2)`, "half"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notes`); !errors.Is(err, ErrUnscoped) {
			t.Errorf("unscoped statement accepted inside a transaction: %v", err)
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatalf("err=%v", err)
	}
	if got := bodies(t, d); len(got) != 0 {
		t.Fatalf("rolled-back insert is visible: %v", got)
	}
	if err := d.Tx(ctx, func(tx DB) error {
		_, err := tx.Exec(ctx, `INSERT INTO notes (user_id, body) VALUES (?1, ?2)`, "whole")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got := bodies(t, d); len(got) != 1 || got[0] != "whole" {
		t.Fatalf("committed insert: %v", got)
	}
}
