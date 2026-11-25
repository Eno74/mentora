package contest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// state is what the runner remembers between its runs (it is started by a
// timer and exits). It holds no secret: no token, no key, no account.
type state struct {
	LastRun *LastRun `json:"lastRun"`
	// PrimaryDown is why the primary backend was last found unusable (one of
	// the dashboard's fallback reasons), or "" when it works. While it is set
	// the fallback backend, if there is one, stands in.
	PrimaryDown string `json:"primaryDown"`
	// Broken: the last attempt found no backend able to work.
	Broken    bool   `json:"broken"`
	LastError string `json:"lastError"`
	// PrimaryModel is the full model name the primary backend last reported.
	PrimaryModel string `json:"primaryModel"`
	// Attempts counts failed runs per contest, for one request of the owner.
	Attempts map[string]attempt `json:"attempts"`
}

type attempt struct {
	RequestedAt int64 `json:"requestedAt"`
	Failures    int   `json:"failures"`
}

func loadState(path string) (*state, error) {
	st := &state{Attempts: map[string]attempt{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("contest: read state: %w", err)
	}
	if err := json.Unmarshal(data, st); err != nil {
		// A damaged file is not worth stopping for: start over.
		return &state{Attempts: map[string]attempt{}}, nil
	}
	if st.Attempts == nil {
		st.Attempts = map[string]attempt{}
	}
	return st, nil
}

func (st *state) save(path string) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("contest: write state: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("contest: write state: %w", err)
	}
	return nil
}

// ErrBusy: another run holds the lock.
var ErrBusy = errors.New("contest: another run is in progress")
