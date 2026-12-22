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

package cache_invalidation_test

import (
	"sync"

	"piko.sh/piko"
	"piko.sh/piko/internal/bootstrap"
)

// capturedContainers maps each server newServer created to the slot its container is
// captured into. piko.SSRServer keeps its container private, so the tests capture it with
// an option that runs while the container is built.
var capturedContainers sync.Map

// newServer creates a server whose container containerOf can return once it is built.
//
// Takes opts (...piko.Option) which configure the server.
//
// Returns *piko.SSRServer which is the new server.
func newServer(opts ...piko.Option) *piko.SSRServer {
	slot := new(*bootstrap.Container)
	server := piko.New(append(opts, func(built *bootstrap.Container) { *slot = built })...)
	capturedContainers.Store(server, slot)
	return server
}

// containerOf returns the container built for a server newServer created.
//
// Takes server (*piko.SSRServer) which was created by newServer.
//
// Returns *bootstrap.Container which is nil until Setup, Generate or Run built it.
func containerOf(server *piko.SSRServer) *bootstrap.Container {
	slot, ok := capturedContainers.Load(server)
	if !ok {
		return nil
	}
	captured, _ := slot.(**bootstrap.Container)
	return *captured
}
