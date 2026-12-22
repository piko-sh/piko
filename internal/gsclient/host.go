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

package gsclient

// HostModule is the TypeScript module behind the piko.sh/pkc import: the typed
// bindings of piko's component API that a GoScript script sees. goscript reads its
// declarations; at run time piko passes an object of this shape to Create. Members
// tagged noThrow need no error check in GoScript.
const HostModule = `/** Version of piko's GoScript component API. */
export const version = 1

/** An element of the component's shadow DOM, reached through p-ref. */
export interface Element {
  /** @goscript-effect noThrow */
  getAttribute(name: string): string | null
  /** @goscript-effect noThrow */
  setAttribute(name: string, value: string): void
  /** @goscript-effect noThrow */
  focus(): void
  readonly textContent: string | null
}

/** A DOM event, reduced to the fields a handler reads. */
export type Event = {
  /** The event type, such as "click". */
  readonly type: string
  /** The value of the target input, select or textarea, or "". */
  readonly value: string
  /** Whether the target checkbox is checked. */
  readonly checked: boolean
  /** The key of a keyboard event, or "". */
  readonly key: string
  /** The detail of a CustomEvent as JSON, or "". */
  readonly detail: string
}

/** The host side of one component instance. */
export interface Context {
  /** The custom element name. */
  readonly tag: string
  /**
   * Copies State() into the template and re-renders. piko does this after every
   * handler and lifecycle call, so only changes made elsewhere (a timer) need it.
   * @goscript-effect noThrow
   */
  invalidate(): void
  /**
   * Dispatches a bubbling, composed CustomEvent from the element.
   * @goscript-effect noThrow
   */
  emit(name: string, detail: string): void
  /**
   * Returns the element marked p-ref="name", or nil before the first render.
   * @goscript-effect noThrow
   */
  ref(name: string): Element | null
  /**
   * Returns an attribute of the host element, or "".
   * @goscript-effect noThrow
   */
  attr(name: string): string
  /**
   * Writes to the console, prefixed with the component's name.
   * @goscript-effect noThrow
   */
  log(message: string): void
}
`

// HostFileName names the synthetic host file that holds HostModule.
const HostFileName = "piko/pkc.ts"
