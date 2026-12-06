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

/// <reference path="../../../shared/types/index.d.ts" />

/**
 * gtag sends a command to Google Analytics via the global gtag function.
 *
 * @param command - The gtag command name (e.g. "config", "event", "js").
 * @param args - The remaining arguments for the command.
 */
declare function gtag(command: string, ...args: unknown[]): void;

/** DataLayerItem holds an analytics record or a sequence of gtag arguments. */
export type DataLayerItem = Record<string, unknown> | IArguments | unknown[];

declare global {
    interface Window {
        /** dataLayer stores Google Analytics records and commands. */
        dataLayer: DataLayerItem[];
    }
}

/** Tracks which analytics modes are active and whether debug logging is on. */
export interface AnalyticsMode {
    /**
     * hasGTM reports whether Google Tag Manager receives events through the data layer.
     */
    hasGTM: boolean;
    /** hasGA4 reports whether GA4 receives events through gtag. */
    hasGA4: boolean;
    /** debugMode enables logging for data layer pushes. */
    debugMode: boolean;
}

/**
 * getPageData reads the current page's analytics metadata from the pk-page-data element
 * on each call, including after client-side navigation.
 *
 * @returns The parsed JSON, or an empty object when the element is missing, empty or
 * contains invalid JSON.
 */
export function getPageData(): Record<string, unknown> {
    const el = document.getElementById('pk-page-data');
    if (!el?.textContent) {
        return {};
    }
    try {
        return JSON.parse(el.textContent) as Record<string, unknown>;
    } catch {
        console.warn('[piko/analytics] Failed to parse pk-page-data JSON');
        return {};
    }
}

/**
 * Dispatches an analytics event to GA4 and/or GTM depending on which modes
 * are active.
 *
 * @param mode - Which analytics modes are active.
 * @param ga4EventName - The GA4 event name passed to gtag().
 * @param ga4Params - Parameters for the GA4 event.
 * @param gtmEventName - The dataLayer event name for GTM.
 * @param gtmParams - Parameters pushed to the dataLayer for GTM.
 */
export function dispatchEvent(
    mode: AnalyticsMode,
    ga4EventName: string,
    ga4Params: Record<string, unknown>,
    gtmEventName: string,
    gtmParams: Record<string, unknown>,
): void {
    if (mode.hasGA4) {
        gtag('event', ga4EventName, ga4Params);
    }

    if (mode.hasGTM) {
        if (mode.debugMode) {
            console.warn(`[piko/analytics] GTM push: ${gtmEventName}`, gtmParams);
        }
        window.dataLayer.push({ event: gtmEventName, ...gtmParams });
    }
}
