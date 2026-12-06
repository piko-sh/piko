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

import { afterEach, describe, expect, it, vi } from 'vitest';

describe('dev extension', () => {
    afterEach(() => {
        delete (window as unknown as { piko?: unknown }).piko;
        vi.unstubAllGlobals();
        vi.restoreAllMocks();
    });

    it('connects on load and closes the stream when the page unloads', async () => {
        vi.spyOn(console, 'debug').mockImplementation(() => {});
        const close = vi.fn();
        const opened: string[] = [];
        vi.stubGlobal('EventSource', class extends EventTarget {
            onopen = null;
            onerror = null;
            close = close;

            constructor(url: string) {
                super();
                opened.push(url);
            }
        });
        (window as unknown as { piko: unknown }).piko = {
            ready: (callback: () => void) => callback(),
            hooks: { on: () => () => undefined },
            nav: { navigate: async () => undefined },
        };

        vi.resetModules();
        await import('./main');
        await vi.waitFor(() => expect(opened).toEqual(['/_piko/dev/events']));

        window.dispatchEvent(new Event('beforeunload'));
        expect(close).toHaveBeenCalledTimes(1);
    });
});
