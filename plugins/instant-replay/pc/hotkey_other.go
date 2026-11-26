//go:build !windows

package pc

import "errors"

func sendHotkey(_ string) error {
	return errors.New("global hotkey sending is only supported on Windows")
}
