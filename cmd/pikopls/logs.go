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

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"piko.sh/piko/wdk/logger"
	"piko.sh/safedisk"
)

const (
	// staleLogMaxAge is how old a pikopls log in the temporary directory must be before
	// start-up removes it.
	staleLogMaxAge = 24 * time.Hour

	// staleLogPattern matches pikopls debug logs and their protocol logs.
	staleLogPattern = "pikopls-*.log*"

	// maxStaleLogRemovals caps how many stale logs one start-up removes.
	maxStaleLogRemovals = 256

	// staleLogListingBatch limits the number of directory entries read at once.
	staleLogListingBatch = 256

	// maxStaleLogScannedEntries caps the number of directory entries inspected at startup.
	maxStaleLogScannedEntries = 1 << 16
)

// resolveLogFile decides whether file logging is enabled and which path it writes to.
//
// Takes fileLogging (bool) which is the --file-logging flag value.
// Takes explicitPath (string) which is the --log-file flag value, or empty for none.
//
// Returns path (string) which is the log file path, empty when logging is disabled.
// Returns enabled (bool) which is true when file logging should be configured.
func resolveLogFile(fileLogging bool, explicitPath string) (path string, enabled bool) {
	if trimmed := strings.TrimSpace(explicitPath); trimmed != "" {
		return filepath.Clean(trimmed), true
	}
	if !fileLogging {
		return "", false
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("pikopls-%d.log", os.Getpid())), true
}

// protocolLogPathFor derives a protocol trace path next to the debug log.
//
// Takes logFile (string) which is the resolved debug log file path.
//
// Returns string which is the protocol log file path.
func protocolLogPathFor(logFile string) string {
	return logFile + ".protocol"
}

// removeStaleLSPLogs removes pikopls log files in directory that were last changed before
// cutoff. Cleanup is best effort, so a failure is logged and never stops the server.
//
// Takes directory (string) which is the directory holding the default logs, normally the
// operating system's temporary directory.
// Takes cutoff (time.Time) which selects logs last modified before this time.
func removeStaleLSPLogs(ctx context.Context, directory string, cutoff time.Time) {
	sandbox, err := safedisk.NewSandbox(directory, safedisk.ModeReadWrite)
	if err != nil {
		getLog().Warn(ctx, "Skipping stale log cleanup: cannot open the log directory",
			logger.String("directory", directory), logger.Error(err))
		return
	}

	removed, err := removeStaleLogsIn(sandbox, cutoff)
	err = errors.Join(err, sandbox.Close())
	if err != nil {
		getLog().Warn(ctx, "Stale log cleanup was incomplete", logger.Int("removed", removed), logger.Error(err))
	}
}

// removeStaleLogsIn removes stale pikopls logs from the sandbox root.
//
// Cleanup scans at most maxStaleLogScannedEntries entries and removes at most
// maxStaleLogRemovals logs. On Unix, only logs owned by the current user qualify.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the directory holding the logs.
// Takes cutoff (time.Time) which selects logs last modified before this time.
//
// Returns int which counts files removed, even if cleanup failed.
// Returns error which reports directory or file failures encountered during cleanup.
func removeStaleLogsIn(sandbox safedisk.Sandbox, cutoff time.Time) (int, error) {
	directory, err := sandbox.Open(".")
	if err != nil {
		return 0, fmt.Errorf("opening log directory: %w", err)
	}

	var failures []error
	removed := 0
	for scanned := 0; scanned < maxStaleLogScannedEntries && removed < maxStaleLogRemovals; {
		entries, listErr := directory.ReadDir(staleLogListingBatch)
		scanned += len(entries)
		batchRemoved, batchFailures := removeStaleLogBatch(sandbox, entries, cutoff, maxStaleLogRemovals-removed)
		removed += batchRemoved
		failures = append(failures, batchFailures...)
		if listErr != nil && !errors.Is(listErr, io.EOF) {
			failures = append(failures, fmt.Errorf("listing log directory: %w", listErr))
		}
		if listErr != nil || len(entries) == 0 {
			break
		}
	}
	if closeErr := directory.Close(); closeErr != nil {
		failures = append(failures, fmt.Errorf("closing log directory: %w", closeErr))
	}
	return removed, errors.Join(failures...)
}

// removeStaleLogBatch removes the stale logs in one batch of directory entries.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the directory holding the entries.
// Takes entries ([]fs.DirEntry) which is the batch to examine.
// Takes cutoff (time.Time) which selects logs last modified before this time.
// Takes budget (int) which caps how many logs the batch may remove.
//
// Returns int which is the number of files removed.
// Returns []error which contains the failures to inspect or remove entries.
func removeStaleLogBatch(sandbox safedisk.Sandbox, entries []fs.DirEntry, cutoff time.Time, budget int) (int, []error) {
	var failures []error
	removed := 0
	for _, entry := range entries {
		if removed >= budget {
			break
		}
		removedEntry, err := removeStaleLog(sandbox, entry, cutoff)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		if removedEntry {
			removed++
		}
	}
	return removed, failures
}

// removeStaleLog removes a matching log older than cutoff if the platform's ownership
// check allows it.
//
// Takes sandbox (safedisk.Sandbox) which is rooted at the directory holding the entry.
// Takes entry (fs.DirEntry) which is the entry to check.
// Takes cutoff (time.Time) which selects logs last modified before this time.
//
// Returns bool which is true when the entry was removed.
// Returns error when the entry cannot be examined or removed.
func removeStaleLog(sandbox safedisk.Sandbox, entry fs.DirEntry, cutoff time.Time) (bool, error) {
	if !isLSPLogFile(entry) {
		return false, nil
	}
	info, err := entry.Info()
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", entry.Name(), err)
	}
	if !ownedByCurrentUser(info) || !info.ModTime().Before(cutoff) {
		return false, nil
	}
	if err := sandbox.Remove(entry.Name()); err != nil {
		return false, fmt.Errorf("removing %s: %w", entry.Name(), err)
	}
	return true, nil
}

// isLSPLogFile reports whether a directory entry is a pikopls debug or protocol log.
//
// Takes entry (fs.DirEntry) which is the entry to check.
//
// Returns bool which is true for regular files matching staleLogPattern.
func isLSPLogFile(entry fs.DirEntry) bool {
	if !entry.Type().IsRegular() {
		return false
	}
	matched, err := filepath.Match(staleLogPattern, entry.Name())
	return err == nil && matched
}
