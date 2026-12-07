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

// Command pikopls serves completions, definitions, hover information, diagnostics and
// document symbols for Piko templates over the Language Server Protocol (LSP).
//
// # Connect an editor
//
// Install the server and put the resulting pikopls executable on your editor's PATH.
//
//	go install piko.sh/piko/cmd/pikopls@latest
//
// For an editor that launches its own language server, use pikopls as the command. With
// no flags it reads LSP messages from standard input and replies on standard output. Add
// --formatting to enable document formatting or --gopls-bridge to ask gopls for Go
// information inside template script blocks. Use --gopls-path if the server cannot find
// the gopls executable.
//
// To connect an editor to a running server over TCP, start the listener and configure the
// editor to connect to the same host and port.
//
//	pikopls --tcp --host 127.0.0.1 --port 4389
//
// The example uses the default TCP address. When --tcp is absent, PIKO_LSP_DRIVER selects
// stdio or tcp and PIKO_LSP_TCP_ADDR supplies the TCP address.
//
// # Connection limits
//
// --max-connections limits concurrent TCP clients to 64 by default. Set it to 1 for a
// private listener. --max-message-bytes limits incoming message bodies to 64 MiB by
// default. --max-pending-messages allows 1024 queued or running messages per connection
// by default. The server disconnects a client that exceeds the pending-message limit.
//
// # Logs and diagnostics
//
// Use --file-logging to write debug logs to pikopls-<pid>.log in the system temporary
// directory, or use --log-file to choose a path. To collect a Go runtime profile, enable
// --pprof and select the port with --pprof-port. The default port is 6060.
//
//	pikopls --version
//	pikopls -h
//
// The first command prints the installed version. The second lists all flags, including
// memory limits, idle memory release and limits on gopls child processes.
package main
