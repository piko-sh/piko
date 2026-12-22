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

// PageStateService reads the server's initial-state island so a component's
// first render starts from the state the server rendered with, instead of the
// compiled defaults (hydration state parity, programme Phase 1).
//
// The island is a JSON script element the page emits:
//
//   <script type="application/json" id="piko-page-state">
//     {"v":1,"page":{...},"components":{"pk-repos":{"open_repos":[...]}}}
//   </script>
//
// A component's slice is applied over the compiled state after its defaults
// are filled and before its attributes are synced, so an attribute still wins
// over a slice value (the server wrote both from the same props). A key the
// compiled state does not already own is ignored: the island can seed a
// component's data but never adds state the component did not declare. A
// missing, malformed, oversized or newer-versioned island is ignored, and the
// component renders from its defaults exactly as before this service existed.

/** PageStateIslandId is the id of the server's initial-state island. */
export const PAGE_STATE_ISLAND_ID = "piko-page-state";

/** PageStateVersion is the island schema version this client reads. */
export const PAGE_STATE_VERSION = 1;

/** MaxPageStateBytes bounds the island a client will parse. */
export const MAX_PAGE_STATE_BYTES = 1024 * 1024;

/** A page's initial state as the server serialised it. */
export interface PageState {
    /** v is the island schema version. */
    v: number;
    /** page is the page-level state, when the server wrote one. */
    page?: Record<string, unknown>;
    /** components is each custom tag's state slice, by tag name. */
    components?: Record<string, Record<string, unknown>>;
}

/** Options for creating a page-state service. */
export interface PageStateServiceOptions {
    /** document is the page's document; defaults to the ambient one. */
    document?: Document;
}

/** Reads the page state island and seeds component state from it. */
export interface PageStateService {
    /** Parses and returns the island, or null when there is none to read. */
    read(): PageState | null;
    /** Returns the page-level state, or undefined. */
    getPageState(): Record<string, unknown> | undefined;
    /**
     * Applies a tag's island slice to a compiled state object.
     *
     * @param tagName - The component's tag name.
     * @param state - The compiled state object to seed.
     * @returns How many state keys the island set.
     */
    applyComponentState(tagName: string, state: Record<string, unknown>): number;
}

const parsedIslands = new WeakMap<Element, PageState | null>();
const warnedReasons = new Set<string>();

function warnOnce(reason: string): void {
    if (warnedReasons.has(reason)) {
        return;
    }
    warnedReasons.add(reason);
    console.warn(`PageStateService: ${reason}`);
}

function isRecord(value: unknown): value is Record<string, unknown> {
    return typeof value === "object" && value !== null && !Array.isArray(value);
}

/* Keys a seed must never write through, even when a state object owns them. */
const UNSAFE_KEYS = new Set(["__proto__", "constructor", "prototype"]);

function parseIsland(element: Element): PageState | null {
    const text = element.textContent ?? "";
    if (text.length === 0) {
        return null;
    }
    if (text.length > MAX_PAGE_STATE_BYTES) {
        warnOnce(`the initial-state island is ${text.length} bytes, over the ${MAX_PAGE_STATE_BYTES} limit; ignored`);
        return null;
    }
    let raw: unknown;
    try {
        raw = JSON.parse(text);
    } catch {
        warnOnce("the initial-state island is not JSON; ignored");
        return null;
    }
    if (!isRecord(raw) || typeof raw.v !== "number") {
        warnOnce("the initial-state island has no version; ignored");
        return null;
    }
    if (raw.v !== PAGE_STATE_VERSION) {
        warnOnce(`the initial-state island is version ${raw.v}, this client reads ${PAGE_STATE_VERSION}; ignored`);
        return null;
    }
    const island: PageState = {v: raw.v};
    if (isRecord(raw.page)) {
        island.page = raw.page;
    }
    if (isRecord(raw.components)) {
        const components: Record<string, Record<string, unknown>> = {};
        for (const [tag, slice] of Object.entries(raw.components)) {
            if (isRecord(slice)) {
                components[tag] = slice;
            }
        }
        island.components = components;
    }
    return island;
}

function readIsland(doc: Document | undefined): PageState | null {
    if (!doc) {
        return null;
    }
    const element = doc.getElementById(PAGE_STATE_ISLAND_ID);
    if (!element) {
        return null;
    }
    if (parsedIslands.has(element)) {
        return parsedIslands.get(element) ?? null;
    }
    const island = parseIsland(element);
    parsedIslands.set(element, island);
    return island;
}

/**
 * Creates a PageStateService.
 *
 * @param options - Configuration, mainly the document for tests.
 * @returns A new PageStateService instance.
 */
export function createPageStateService(options: PageStateServiceOptions = {}): PageStateService {
    const doc = options.document ?? (typeof document !== "undefined" ? document : undefined);

    return {
        read(): PageState | null {
            return readIsland(doc);
        },

        getPageState(): Record<string, unknown> | undefined {
            return readIsland(doc)?.page;
        },

        applyComponentState(tagName: string, state: Record<string, unknown>): number {
            const slice = readIsland(doc)?.components?.[tagName.toLowerCase()];
            if (!slice) {
                return 0;
            }
            let applied = 0;
            for (const [key, value] of Object.entries(slice)) {
                if (UNSAFE_KEYS.has(key) || value === undefined) {
                    continue;
                }
                if (!Object.prototype.hasOwnProperty.call(state, key)) {
                    continue;
                }
                state[key] = value;
                applied++;
            }
            return applied;
        },
    };
}
