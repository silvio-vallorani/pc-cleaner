//go:build !windows

package gitstate

import "os/exec"

func HideConsole(*exec.Cmd) {}
