//go:build !windows

package hysteria

import "os/exec"

// hideWindow is only needed on Windows.
func hideWindow(*exec.Cmd) {}
