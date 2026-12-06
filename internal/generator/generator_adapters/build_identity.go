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

package generator_adapters

import (
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"piko.sh/safedisk"
)

const (
	// pikoModulePath is the module path of piko itself.
	pikoModulePath = "piko.sh/piko"

	// identityFieldSeparator separates the fields of a build identity.
	identityFieldSeparator = " "
)

// RunningBuildIdentity identifies the Piko compiler used to generate page outputs.
//
// It uses the module version and checksum when available, or the running executable for
// local and development builds. A different identity invalidates previously generated
// outputs.
//
// Returns string which is the identity, empty when neither can be determined. An empty
// identity turns page output reuse off.
func RunningBuildIdentity() string {
	info, ok := debug.ReadBuildInfo()
	if ok {
		if module := pikoModuleOf(info); module != nil && module.Replace == nil && module.Sum != "" && module.Version != "(devel)" {
			return strings.Join([]string{"module", module.Version, module.Sum, runtime.Version()}, identityFieldSeparator)
		}
	}
	return executableIdentity()
}

// pikoModuleOf returns the piko module a binary was built with.
//
// Takes info (*debug.BuildInfo) which describes the binary.
//
// Returns *debug.Module which is the piko module, or nil when piko is the main module or
// absent.
func pikoModuleOf(info *debug.BuildInfo) *debug.Module {
	for _, dependency := range info.Deps {
		if dependency != nil && dependency.Path == pikoModulePath {
			return dependency
		}
	}
	return nil
}

// executableIdentity identifies the running executable by path, size and modification
// time.
//
// Returns string which is empty when the executable cannot be found or statted.
func executableIdentity() string {
	executable, err := os.Executable()
	if err != nil {
		return ""
	}
	return fileIdentity(executable)
}

// fileIdentity identifies a file by path, size and modification time, statting it through
// a read-only sandbox rooted at its directory.
//
// Takes path (string) which is the absolute path of the file.
//
// Returns string which is empty when the file cannot be statted.
func fileIdentity(path string) string {
	sandbox, err := safedisk.NewSandbox(filepath.Dir(path), safedisk.ModeReadOnly)
	if err != nil {
		return ""
	}
	info, err := sandbox.Stat(filepath.Base(path))
	closeErr := sandbox.Close()
	if err != nil || closeErr != nil {
		return ""
	}
	return strings.Join([]string{
		"executable", path, strconv.FormatInt(info.Size(), 10),
		strconv.FormatInt(info.ModTime().UnixNano(), 10), runtime.Version(),
	}, identityFieldSeparator)
}
