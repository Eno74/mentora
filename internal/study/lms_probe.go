package study

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"harness/internal/lms"
	"harness/internal/secretbox"
)

// LMSProbeClient opens the stored LMS session of a user for a probe
// (lms.Probe): read from the database as it is, without the store (which
// would migrate it), and without changing anything in it. It returns the
// client and the connection's kind.
func LMSProbeClient(ctx context.Context, db *sql.DB, box *secretbox.Box, userID int64, o lms.Options) (*lms.Client, string, error) {
	var base, kind string
	var dataKey, sealed []byte
	err := db.QueryRowContext(ctx, `SELECT url, kind, data_key, session FROM lms_connections WHERE user_id = ?`, userID).
		Scan(&base, &kind, &dataKey, &sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", fmt.Errorf("user %d has no LMS connection", userID)
	}
	if err != nil {
		return nil, "", err
	}
	if len(sealed) == 0 {
		return nil, "", lms.ErrSession
	}
	s := &Service{Box: box}
	data, err := s.lmsBox(userID, dataKey)
	if err != nil {
		return nil, "", fmt.Errorf("open the connection's key: %w", err)
	}
	var sess lms.Session
	if err := openJSON(data, sealed, lmsContext("session", userID), &sess); err != nil {
		return nil, "", fmt.Errorf("open the session: %w", err)
	}
	c, err := lms.NewClient(base, sess, o)
	return c, kind, err
}
