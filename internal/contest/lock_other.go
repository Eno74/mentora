//go:build !unix

package contest

import "errors"

// Lock is not available off Unix: the runner runs on Linux, and other systems
// only build the code.
func Lock(string) (release func(), err error) {
	return nil, errors.New("contest: the runner needs a Unix system for its run lock")
}
