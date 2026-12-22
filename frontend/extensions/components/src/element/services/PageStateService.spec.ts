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

import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import {
  createPageStateService,
  MAX_PAGE_STATE_BYTES,
  PAGE_STATE_ISLAND_ID,
  PAGE_STATE_VERSION,
} from "./PageStateService";

function mountIsland(payload: string): void {
  const element = document.createElement("script");
  element.type = "application/json";
  element.id = PAGE_STATE_ISLAND_ID;
  element.textContent = payload;
  document.body.appendChild(element);
}

describe("PageStateService", () => {
  let warn: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    document.body.innerHTML = "";
    warn = vi.spyOn(console, "warn").mockImplementation(() => {});
  });

  afterEach(() => {
    warn.mockRestore();
  });

  it("reads a valid island and its page state", () => {
    mountIsland(JSON.stringify({ v: PAGE_STATE_VERSION, page: { title: "Repos" } }));
    const service = createPageStateService({ document });
    expect(service.read()).toEqual({ v: PAGE_STATE_VERSION, page: { title: "Repos" } });
    expect(service.getPageState()).toEqual({ title: "Repos" });
  });

  it("returns null when the page has no island", () => {
    const service = createPageStateService({ document });
    expect(service.read()).toBeNull();
    expect(service.getPageState()).toBeUndefined();
    expect(service.applyComponentState("pk-repos", { open_repos: [] })).toBe(0);
  });

  it("sets only state keys the component already owns", () => {
    mountIsland(
      JSON.stringify({
        v: PAGE_STATE_VERSION,
        components: { "pk-repos": { open_repos: ["a"], injected: "no", clean: true } },
      })
    );
    const service = createPageStateService({ document });
    const state: Record<string, unknown> = { open_repos: [], clean: false, search: "" };
    expect(service.applyComponentState("PK-REPOS", state)).toBe(2);
    expect(state).toEqual({ open_repos: ["a"], clean: true, search: "" });
    expect(Object.prototype.hasOwnProperty.call(state, "injected")).toBe(false);
  });

  it("never writes prototype keys even when the state owns them", () => {
    mountIsland(
      JSON.stringify({
        v: PAGE_STATE_VERSION,
        components: { "pk-thing": { __proto__: { polluted: true }, constructor: 1, prototype: 2, ok: "yes" } },
      })
    );
    const service = createPageStateService({ document });
    const state: Record<string, unknown> = { ok: "no" };
    expect(service.applyComponentState("pk-thing", state)).toBe(1);
    expect(state.ok).toBe("yes");
    expect(({} as Record<string, unknown>).polluted).toBeUndefined();
  });

  it("ignores malformed JSON", () => {
    mountIsland("{not json");
    const service = createPageStateService({ document });
    expect(service.read()).toBeNull();
    expect(warn).toHaveBeenCalled();
  });

  it("ignores an island without a version", () => {
    mountIsland(JSON.stringify({ components: {} }));
    const service = createPageStateService({ document });
    expect(service.read()).toBeNull();
  });

  it("ignores a newer island version", () => {
    mountIsland(JSON.stringify({ v: PAGE_STATE_VERSION + 1, page: {} }));
    const service = createPageStateService({ document });
    expect(service.read()).toBeNull();
    expect(warn).toHaveBeenCalled();
  });

  it("ignores an island over the size limit", () => {
    mountIsland(JSON.stringify({ v: PAGE_STATE_VERSION, pad: "x".repeat(MAX_PAGE_STATE_BYTES) }));
    const service = createPageStateService({ document });
    expect(service.read()).toBeNull();
    expect(warn).toHaveBeenCalled();
  });

  it("parses an island once per element", () => {
    mountIsland(JSON.stringify({ v: PAGE_STATE_VERSION, components: { "pk-a": { x: 1 } } }));
    const service = createPageStateService({ document });
    const first = service.read();
    const second = service.read();
    expect(first).not.toBeNull();
    expect(second).toBe(first);
  });

  it("skips component entries that are not objects", () => {
    mountIsland(
      JSON.stringify({ v: PAGE_STATE_VERSION, components: { "pk-bad": "nope", "pk-good": { x: 1 } } })
    );
    const service = createPageStateService({ document });
    expect(service.read()?.components).toEqual({ "pk-good": { x: 1 } });
  });
});
