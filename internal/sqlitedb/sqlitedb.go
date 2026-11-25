// Package sqlitedb opens the SQLite file a service keeps its state in.
package sqlitedb

import (
	"database/sql"

	_ "modernc.org/sqlite"
)

// Open opens (and creates) the database at path with WAL, foreign keys and a
// busy timeout.
//
// The pool holds one connection, so statements run one at a time and a
// transaction is serializable without further locking. The price: code must
// finish reading a *sql.Rows before it issues another statement, and inside a
// transaction it must use the transaction only.
func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
