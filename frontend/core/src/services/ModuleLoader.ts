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

import {applyPageCSPToken} from '@/core/cspToken';

/** Handles loading ES modules during SPA navigation. */
export interface ModuleLoader {
    /**
     * Starts the module scripts found in a parsed document.
     *
     * @param doc - The parsed document to extract module scripts from.
     * @returns A promise that settles once every script this call started has loaded or
     * failed, or undefined when it started none.
     */
    loadFromDocument(doc: Document): Promise<void> | undefined;

    /**
     * Loads module scripts from a parsed document and awaits their execution via dynamic import.
     * @param doc - The parsed document to extract module scripts from.
     */
    loadFromDocumentAsync(doc: Document): Promise<void>;

    /**
     * Checks whether a module has already been loaded.
     * @param src - The module URL to check.
     * @returns True if the module has been loaded.
     */
    hasLoaded(src: string): boolean;

    /**
     * Gets the set of loaded module URLs.
     * @returns The set of URLs for all loaded modules.
     */
    getLoadedModules(): Set<string>;
}

/**
 * Creates a ModuleLoader for loading ES modules during SPA navigation.
 * Tracks loaded modules to prevent duplicate loading.
 * @returns A new ModuleLoader instance.
 */
export function createModuleLoader(): ModuleLoader {
    const loadedModuleScripts = new Set<string>();

    /**
     * Starts loading a module unless its URL was already loaded.
     *
     * @param src - The module URL to load.
     * @returns A promise that settles once the script has loaded or failed, or undefined
     * when it was already loaded.
     */
    function loadScript(src: string): Promise<void> | undefined {
        if (loadedModuleScripts.has(src)) {
            return undefined;
        }
        loadedModuleScripts.add(src);
        const newScript = document.createElement('script');
        newScript.type = 'module';
        newScript.src = src;
        const loaded = new Promise<void>(resolve => {
            newScript.addEventListener('load', () => resolve(), {once: true});
            newScript.addEventListener('error', () => resolve(), {once: true});
        });
        document.body.appendChild(applyPageCSPToken(newScript));
        return loaded;
    }

    return {
        loadFromDocument(doc: Document) {
            const loads: Promise<void>[] = [];
            const moduleScripts = doc.querySelectorAll('script[type="module"]');
            moduleScripts.forEach(scriptElement => {
                const src = scriptElement.getAttribute('src');
                const loaded = src ? loadScript(src) : undefined;
                if (loaded) {
                    loads.push(loaded);
                }
            });
            if (loads.length === 0) {
                return undefined;
            }
            return Promise.all(loads).then(() => undefined);
        },

        async loadFromDocumentAsync(doc: Document) {
            const loadPromises: Promise<unknown>[] = [];
            let failCount = 0;

            const moduleScripts = doc.querySelectorAll('script[type="module"]');
            moduleScripts.forEach(scriptEl => {
                const src = scriptEl.getAttribute('src');
                if (src && !loadedModuleScripts.has(src)) {
                    loadedModuleScripts.add(src);
                    loadPromises.push(
                        import(/* webpackIgnore: true */ src).catch(err => {
                            failCount++;
                            console.error(`ModuleLoader: Failed to load module ${src}:`, err);
                        })
                    );
                }
            });

            await Promise.all(loadPromises);

            if (failCount > 0) {
                console.error(`ModuleLoader: ${failCount}/${loadPromises.length} module(s) failed to load`);
            }
        },

        hasLoaded(src: string) {
            return loadedModuleScripts.has(src);
        },

        getLoadedModules() {
            return loadedModuleScripts;
        }
    };
}

/**
 * Initialises a module loader with existing scripts already present on the page.
 * @param loader - The module loader to initialise.
 */
export function initModuleLoaderFromPage(loader: ModuleLoader): void {
    const initialScripts = document.querySelectorAll('script[type="module"]');
    const loadedModules = loader.getLoadedModules();

    initialScripts.forEach(scriptEl => {
        const src = scriptEl.getAttribute('src');
        if (src) {
            loadedModules.add(src);
        }
    });
}
