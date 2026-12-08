//go:build !unix

package chat

import "os/exec"

func configureCommand(cmd *exec.Cmd) {}
