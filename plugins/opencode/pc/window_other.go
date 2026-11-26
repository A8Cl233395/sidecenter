//go:build !windows

package pc

import "errors"

func isOpenCodeFocused(_, _, _ string) bool { return false }

func focusOrLaunchSession(_, _, _ string) (string, error) {
	return "", errors.New("unsupported OS")
}
