// Copyright 2026 PolitePixels Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// This project stands against fascism, authoritarianism, and all forms of
// oppression. We built this to empower people, not to enable those who would
// strip others of their rights and dignity.

//go:build unix

package browser

import (
	"errors"
	"os/exec"
	"syscall"
)

// configureServerProcessGroup starts the server in its own process group so it and its
// children can be stopped together.
//
// Takes command (*exec.Cmd) which is the server command to configure.
func configureServerProcessGroup(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killServerProcessTree kills the server's process group when the server was started in
// one of its own, and otherwise the server process alone. Once the server has been
// reaped, call it only straight after the reap: a child the server started may still be
// running in the group, but a group with no members left frees the ID for reuse.
//
// Takes command (*exec.Cmd) which is the started server command.
//
// Returns error when the kill signal cannot be delivered.
func killServerProcessTree(command *exec.Cmd) error {
	if command.SysProcAttr == nil || !command.SysProcAttr.Setpgid {
		return ignoreFinishedProcess(command.Process.Kill())
	}
	err := syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}
