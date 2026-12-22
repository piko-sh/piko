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

// Package gsclient holds the parts of GoScript client-script support that a production
// server needs without the goscript compiler: reading a component's descriptor from its
// source, generating the TypeScript binding module piko compiles in its place, the
// content-addressed product store and its HTTP handler, and the catalogue of compiled
// components that inspection tools read.
//
// A lang="gs" script is a GoScript package. A component declares a State struct (its
// reactive state and props), a Create constructor that takes the piko component context
// and the initial State, and methods: State() State returns the state the template
// reads, every other exported method is an event handler, and Connected, Disconnected
// and Updated are lifecycle hooks:
//
//	<script lang="gs">
//	package counter
//
//	import "piko.sh/pkc"
//
//	type State struct {
//		Count int32 `json:"count"`
//	}
//
//	type Counter struct {
//		ctx   pkc.Context
//		state State
//	}
//
//	func Create(ctx pkc.Context, initial State) *Counter {
//		return &Counter{ctx: ctx, state: initial}
//	}
//
//	func (c *Counter) State() State { return c.state }
//
//	func (c *Counter) Increment() {
//		c.state.Count++
//		c.ctx.emit("changed", "")
//	}
//	</script>
//
// The template keeps piko's syntax (p-text="state.count", p-on:click="increment").
// Handlers take no argument or one pkc.Event. piko copies State() into the template's
// reactive state after every call into the instance; ctx.invalidate() does the same
// for changes made outside a call, such as in a timer.
//
// A page (.pk) script exports package functions instead; each is a handler that
// p-on attributes name, called with no argument or one pkc.Event.
package gsclient
