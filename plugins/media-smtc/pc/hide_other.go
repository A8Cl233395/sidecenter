//go:build !windows

package pc

import "os/exec"

func hideChildWindow(_ *exec.Cmd) {}
