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

import fragmentMorpher from '@/core/fragmentMorpher';
import {applyPageCSPToken, cloneWithPageCSPToken, parseWithPageCSPToken} from '@/core/cspToken';
import {getNodeKey, transformRelativeKeys} from '@/pk/getNodeKey';
import type {ModuleLoader} from '@/services/ModuleLoader';
import type {SpriteSheetManager} from '@/services/SpriteSheetManager';
import type {LinkHeaderParser} from '@/services/LinkHeaderParser';
import {HookEvent, type HookManager} from '@/services/HookManager';
import {
    type DOMOperations,
    type WindowOperations,
    type HTTPOperations,
    browserDOMOperations,
    browserWindowOperations,
    browserHTTPOperations
} from '@/core/BrowserAPIs';
import {buildRemoteUrl, isSameOriginUrl} from '@/core/URLUtils';
import {getGlobalPageContext} from '@/services/PageContext';
import {runtimeVersionGate as browserRuntimeVersionGate, type RuntimeVersionGate} from '@/core/RuntimeVersion';
import {
    _executeBeforeRender,
    _executeAfterRender,
    _executeUpdated,
    _executeConnectedForPartials
} from '@/pk';
import {reportDiagnostic} from '@/services/DiagnosticReporter';
import {
    beginRemoteRender,
    remoteRenderKey,
    settleRemoteRender,
    undoPartialHistory,
    writePartialHistory,
    type PartialHistoryMode,
    type PartialHistoryWrite,
    type RemoteHistoryTarget
} from '@/core/partialHistory';

/** Bit shift amount for simple hash calculation. */
const HASH_SHIFT = 5;

/** Radix for converting hash to string. */
const HASH_RADIX = 36;

/**
 * Computes a simple numeric hash of a string and returns it in base-36.
 *
 * @param str - The string to hash.
 * @returns The base-36 encoded hash.
 */
function sha1(str: string): string {
    let h = 0;
    const length = str.length;
    for (let i = 0; i < length; i++) {
        h = ((h << HASH_SHIFT) - h + str.charCodeAt(i)) | 0;
    }
    return h.toString(HASH_RADIX);
}

/** Represents a primitive form value or an unset entry. */
type FormDataValue = string | number | boolean | null | undefined;

/** Plain object of form data values. */
type FormDataObject = Record<string, FormDataValue | FormDataValue[]>;

/** Accepted input types for form data conversion. */
type FormDataInput = FormData | URLSearchParams | Map<string, FormDataValue | FormDataValue[]> | FormDataObject;

/**
 * Converts various form data input types into URLSearchParams.
 *
 * @param input - The form data to convert.
 * @returns URLSearchParams, or undefined if the input type is unrecognised.
 */
function buildFormData(input: FormDataInput): URLSearchParams | undefined {
    if (input instanceof URLSearchParams) {
        return input;
    }

    const params = new URLSearchParams();

    if (input instanceof FormData) {
        for (const [key, value] of input.entries()) {
            if (typeof value === 'string') {
                params.append(key, value);
            }
        }
        return params;
    }

    if (input instanceof Map || typeof input === 'object') {
        const entries =
            input instanceof Map ? input.entries() : Object.entries(input);

        for (const [key, value] of entries) {
            if (Array.isArray(value)) {
                value.forEach(v => {
                    if (v !== null && v !== undefined) {
                        params.append(key, String(v));
                    }
                });
            } else if (value !== null && value !== undefined) {
                params.append(key, String(value));
            }
        }
        return params;
    }

    console.warn('RemoteRenderer: `options.formData` was provided but is not a recognised type. Ignoring.');
    return undefined;
}

/**
 * Inserts page-scoped style blocks from a parsed document into the live document head.
 *
 * @param parsedDoc - The parsed document containing style blocks.
 * @param domOps - DOM operations implementation.
 */
function processStyleBlocks(parsedDoc: Document, domOps: DOMOperations): void {
    const styleBlocks = parsedDoc.querySelectorAll<HTMLStyleElement>('style[pk-page]');
    styleBlocks.forEach(srcStyleEl => {
        // eslint-disable-next-line @typescript-eslint/no-unnecessary-condition -- Node.textContent is string | null per DOM spec
        const cssText = srcStyleEl.textContent ?? '';
        if (!cssText.trim()) {
            return;
        }

        const pageId = (parsedDoc.querySelector('#app') as HTMLElement | null)?.dataset.pageid;
        const styleKey = pageId ?? sha1(cssText);

        if (domOps.getHead().querySelector(`style[data-pk-style-key="${styleKey}"]`)) {
            return;
        }

        const newStyleEl = domOps.createElement('style');
        newStyleEl.setAttribute('pk-page', '');
        newStyleEl.setAttribute('data-pk-style-key', styleKey);
        newStyleEl.textContent = cssText;
        domOps.getHead().appendChild(applyPageCSPToken(newStyleEl));
    });
}

/**
 * Syncs specified attributes from the source element onto the patch target.
 *
 * @param target - The patch target with attribute sync configuration.
 * @param sourceEl - The source element to copy attributes from.
 */
function syncPatchAttributes(target: PatchTarget, sourceEl: Element): void {
    if (!target.patchAttributes || !target.patchLocation) {
        return;
    }
    for (const attr of Array.from(sourceEl.attributes)) {
        const shouldSync = target.patchAttributes.includes(attr.name);
        const isDifferent = target.patchLocation.getAttribute(attr.name) !== attr.value;
        if (shouldSync && isDifferent) {
            target.patchLocation.setAttribute(attr.name, attr.value);
        }
    }
}

/**
 * Target specification for patching remote content into the DOM.
 */
export interface PatchTarget {
    /** CSS selector to find the source element in fetched HTML. */
    querySelector?: string;
    /** DOM element where content will be patched. */
    patchLocation?: HTMLElement;
    /** Whether to patch only children, not the root element. */
    childrenOnly?: boolean;
    /** Selects replacement or morphing. */
    patchMethod?: 'replace' | 'morph';
    /** Attributes to sync from source to target. */
    patchAttributes?: string[];
    /** Keeps parent CSS scopes during a morph. */
    preservePartialScopes?: boolean;
    /** Limits a morph to the listed attributes when the list is nonempty. */
    ownedAttributes?: string[];
}

/**
 * Options for fetching and rendering remote HTML content.
 */
export interface RemoteRenderOptions {
    /** URL of the remote content to fetch. */
    src: string;
    /** Query parameters to append to the URL. */
    args?: Record<string, string | number>;
    /** Form data to send as POST body. */
    formData?: FormData | URLSearchParams | Map<string, FormDataValue | FormDataValue[]> | FormDataObject;
    /** Default patch method for all targets. */
    patchMethod?: 'replace' | 'morph';
    /** Default attributes to sync for all targets. */
    patchAttributes?: string[];
    /** Default childrenOnly setting for all targets. */
    childrenOnly?: boolean;
    /** Multiple patch targets for the fetched content. */
    targets?: PatchTarget[];
    /** CSS selector for single-target rendering. */
    querySelector?: string;
    /** DOM element for single-target rendering. */
    patchLocation?: HTMLElement;
    /** Keeps parent CSS scopes during a morph. */
    preservePartialScopes?: boolean;
    /** Limits a morph to the listed attributes when the list is nonempty. */
    ownedAttributes?: string[];
    /**
     * Writes `args` to the URL so Back and Forward can repeat the render.
     *
     * The target must be a single element with a `partial_name` or `id`. Other query
     * parameters are kept. Omit `history` to leave the URL unchanged.
     */
    history?: PartialHistoryMode;
}

/**
 * Dependencies for creating a RemoteRenderer.
 */
export interface RemoteRendererDependencies {
    /** Module loader for loading scripts from fetched content. */
    moduleLoader: ModuleLoader;
    /** Sprite sheet manager for merging SVG sprites. */
    spriteSheetManager: SpriteSheetManager;
    /** Parser for Link headers from responses. */
    linkHeaderParser: LinkHeaderParser;
    /** Callback invoked after DOM is updated. */
    onDOMUpdated: (root: HTMLElement) => void;
    /** Provides DOM access and defaults to the browser document. */
    domOps?: DOMOperations;
    /** Provides window access and defaults to the browser window. */
    windowOps?: WindowOperations;
    /** Sends requests and defaults to browser fetch. */
    http?: HTTPOperations;
    /** Hook manager for analytics events. */
    hookManager?: HookManager;
    /** Tracks whether the server still runs this tab's runtime build. Defaults to the tab's gate. */
    runtimeVersionGate?: RuntimeVersionGate;
}

/**
 * Fetches and patches remote HTML fragments into the DOM.
 */
export interface RemoteRenderer {
    /**
     * Fetches remote content and patches the target elements.
     *
     * @param options - The fragment URL and patch settings.
     * @returns True after a patch or when a newer render takes over, and false when the
     * content cannot be fetched or applied or when a full page load begins.
     */
    render(options: RemoteRenderOptions): Promise<boolean>;

    /** Patches an HTML string directly into the DOM at the given selector. */
    patchPartial(htmlString: string, cssSelector: string): void;
}

/**
 * Context required to apply a single patch operation.
 */
interface ApplyPatchContext {
    /** The resolved patch target with a guaranteed patchLocation. */
    target: PatchTarget & { patchLocation: HTMLElement };
    /** The source element from the fetched document. */
    sourceEl: Element;
    /** The method to use for patching. */
    patchMethod: 'replace' | 'morph';
    /** Callback invoked after DOM is updated. */
    onDOMUpdated: (root: HTMLElement) => void;
    /** DOM operations implementation. */
    domOps: DOMOperations;
}

/**
 * Applies a patch from source content to a DOM target using morph or replace.
 *
 * @param ctx - The patch context containing target, source, and dependencies.
 */
function applyPatch(ctx: ApplyPatchContext): void {
    const {target, sourceEl, patchMethod, onDOMUpdated, domOps} = ctx;
    const {patchLocation} = target;

    if (patchLocation.hasAttribute('partial')) {
        _executeBeforeRender(patchLocation);
    }

    if (patchMethod === 'morph') {
        fragmentMorpher(patchLocation, sourceEl as HTMLElement, {
            childrenOnly: target.childrenOnly,
            preservePartialScopes: target.preservePartialScopes,
            ownedAttributes: target.ownedAttributes,
            getNodeKey,
            onNodeAdded(node) {
                if (node.nodeType === 1) {
                    onDOMUpdated(node as HTMLElement);
                }
                return node;
            },
            onBeforeElUpdated(fromEl, toEl) {
                return !fromEl.isEqualNode(toEl) && fromEl !== domOps.getActiveElement();
            }
        });
    } else {
        patchLocation.replaceChildren(cloneWithPageCSPToken(sourceEl.children, patchLocation.ownerDocument));
        onDOMUpdated(patchLocation);
    }

    syncPatchAttributes(target, sourceEl);

    if (patchLocation.hasAttribute('partial')) {
        _executeAfterRender(patchLocation);
        _executeUpdated(patchLocation, {patchMethod});
    }
}

/**
 * Looks for a matching descendant of the fetched root.
 *
 * @param rootEl - The fetched root.
 * @param selector - An optional CSS selector for the source element.
 * @returns The match or the root when no match is found.
 */
function findSourceElement(rootEl: Element, selector: string | undefined): Element | null {
    if (!selector) {
        return rootEl;
    }
    const matched = rootEl.querySelector(selector);
    if (!matched) {
        console.warn(`RemoteRenderer: selector "${selector}" not found`);
        reportDiagnostic({kind: 'fragment-selector-not-found', name: selector, source: 'remoteRender'});
    }
    return matched ?? rootEl;
}

/**
 * Builds the list of patch targets from render options, including any inline target.
 *
 * @param options - The remote render options.
 * @returns The list of patch targets.
 */
function buildTargetsList(options: RemoteRenderOptions): PatchTarget[] {
    const targets = options.targets ?? [];
    if (options.querySelector ?? options.patchLocation) {
        targets.push({
            querySelector: options.querySelector ?? undefined,
            patchLocation: options.patchLocation ?? undefined,
            patchMethod: options.patchMethod ?? undefined,
            patchAttributes: options.patchAttributes ?? undefined,
            childrenOnly: options.childrenOnly ?? true,
            preservePartialScopes: options.preservePartialScopes ?? undefined,
            ownedAttributes: options.ownedAttributes ?? undefined
        } as PatchTarget);
    }
    return targets;
}

/**
 * Dependencies needed to fetch a remote fragment.
 */
interface FetchContext {
    /** Parser for Link headers from responses. */
    linkHeaderParser: LinkHeaderParser;
    /** HTTP operations implementation. */
    http: HTTPOperations;
    /** Window operations for page reload fallback. */
    windowOps: WindowOperations;
    /** Tracks whether the server still runs this tab's runtime build. */
    runtimeVersionGate: RuntimeVersionGate;
}

/** Records the fragment HTML, a failure or a page reload. */
type FragmentResult = {kind: 'html'; html: string} | {kind: 'failed'} | {kind: 'reloading'};

/**
 * Records whether the render patched, was superseded, reloaded or failed.
 */
type RenderOutcome = 'patched' | 'superseded' | 'reloading' | 'failed';

/**
 * Requests remote HTML and applies the response's `Link` headers.
 *
 * A successful response without fragment support starts a full page reload. A fragment
 * from a different build still patches the DOM, and the next navigation loads in full.
 *
 * @param fullUrl - The URL to fetch.
 * @param options - Render options that can supply form data for a POST.
 * @param ctx - The request, header parsing and page reload dependencies.
 * @param signal - Aborts the request when a newer render of the same target starts.
 * @returns A promise for the HTML, a failure when the response is not OK, or a reload
 * when the response lacks fragment support. Rejects when the request fails or is aborted.
 */
async function fetchFragment(
    fullUrl: string,
    options: RemoteRenderOptions,
    ctx: FetchContext,
    signal: AbortSignal
): Promise<FragmentResult> {
    const fetchOptions: RequestInit = {method: 'GET', signal};

    if (options.formData) {
        fetchOptions.method = 'POST';
        const body = buildFormData(options.formData);
        if (body) {
            fetchOptions.body = body.toString();
            fetchOptions.headers = {
                'Content-Type': 'application/x-www-form-urlencoded'
            };
        }
    }

    const response = await ctx.http.fetch(fullUrl, fetchOptions);
    ctx.runtimeVersionGate.observe(response.headers);
    if (!response.ok) {
        console.error('RemoteRenderer: fetch failed', response.status, response.statusText);
        return {kind: 'failed'};
    }

    const responseType = response.headers.get('X-PP-Response-Support');
    if (responseType !== 'fragment-patch') {
        console.error(`RemoteRenderer: expected 'fragment-patch' response but got '${responseType ?? 'none'}'. Reloading page.`);
        ctx.windowOps.locationReload();
        return {kind: 'reloading'};
    }

    const linkHeader = response.headers.get('Link');
    if (linkHeader) {
        ctx.linkHeaderParser.parseAndApply(linkHeader);
    }

    return {kind: 'html', html: await response.text()};
}

/**
 * Dependencies for applying render targets to the DOM.
 */
interface ApplyRenderTargetsDeps {
    /** Callback invoked after the DOM is updated. */
    onDOMUpdated: (root: HTMLElement) => void;
    /** DOM operations implementation. */
    domOps: DOMOperations;
    /** Hook manager for analytics events. */
    hookManager?: HookManager;
}

/**
 * Loads document modules and reruns page-context callbacks for cached modules.
 *
 * @param parsedDoc - The document that contains the module scripts.
 * @param moduleLoader - The loader that identifies cached scripts.
 * @returns A promise for the document load. Cached callbacks run independently.
 */
async function reloadCachedModules(parsedDoc: Document, moduleLoader: ModuleLoader): Promise<void> {
    const moduleScripts = parsedDoc.querySelectorAll('script[type="module"]');
    const cachedScripts: string[] = [];
    for (const scriptEl of Array.from(moduleScripts)) {
        const src = scriptEl.getAttribute('src');
        if (src && moduleLoader.hasLoaded(src)) {
            cachedScripts.push(src);
        }
    }

    await moduleLoader.loadFromDocumentAsync(parsedDoc);

    if (cachedScripts.length > 0) {
        const pageContext = getGlobalPageContext();
        for (const src of cachedScripts) {
            void pageContext.loadModule(src).catch((err: unknown) => {
                console.error('[RemoteRenderer] Failed to reload cached module:', err);
            });
        }
    }
}

/**
 * Patches render targets and emits lifecycle hooks.
 *
 * @param targets - The patch destinations.
 * @param rootEl - The fetched content.
 * @param options - The request URL and default patch settings.
 * @param deps - DOM operations and lifecycle hooks.
 */
function applyRenderTargets(
    targets: PatchTarget[],
    rootEl: Element,
    options: RemoteRenderOptions,
    deps: ApplyRenderTargetsDeps
): void {
    for (const target of targets) {
        if (!target.patchLocation) {
            console.warn('RemoteRenderer: target has no patchLocation');
            continue;
        }

        const sourceEl = findSourceElement(rootEl, target.querySelector);
        if (!sourceEl) {
            console.warn('RemoteRenderer: no valid element in fetched HTML');
            return;
        }

        transformRelativeKeys(sourceEl, target.patchLocation);

        applyPatch({
            target: {...target, patchLocation: target.patchLocation},
            sourceEl,
            patchMethod: target.patchMethod ?? options.patchMethod ?? 'replace',
            onDOMUpdated: deps.onDOMUpdated,
            domOps: deps.domOps
        });

        // eslint-disable-next-line @typescript-eslint/prefer-nullish-coalescing -- Need || for empty string fallback
        const patchLocationId = target.querySelector || target.patchLocation.id || 'unknown';
        deps.hookManager?.emit(HookEvent.PARTIAL_RENDER, {
            src: options.src,
            patchLocation: patchLocationId,
            timestamp: Date.now()
        });

        _executeConnectedForPartials(target.patchLocation);
    }
}

/**
 * Finds the only element a render will patch.
 *
 * @param options - The render options.
 * @returns The inline patch location, or the patch location of the only target.
 */
function singlePatchLocation(options: RemoteRenderOptions): HTMLElement | undefined {
    if (options.patchLocation) {
        return options.patchLocation;
    }
    if (options.targets?.length === 1) {
        return options.targets[0].patchLocation;
    }
    return undefined;
}

/**
 * Stores render arguments in the URL before fetching the fragment.
 *
 * The render proceeds with a warning if it lacks a single named target or a
 * same-origin source path.
 *
 * @param options - The render options with `history` set.
 * @param mode - Whether to push or replace the history entry.
 * @param windowOps - Window operations implementation.
 * @returns The write, so a failed render can undo it, or null when nothing was written.
 */
function recordRemoteHistory(
    options: RemoteRenderOptions,
    mode: PartialHistoryMode,
    windowOps: WindowOperations
): PartialHistoryWrite | null {
    const element = singlePatchLocation(options);
    const partialName = element?.getAttribute('partial_name');
    const name = partialName ?? element?.id;
    if (!element || !name) {
        console.warn('RemoteRenderer: history skipped: the render needs one target with a partial_name or an id');
        return null;
    }
    const src = new URL(options.src, windowOps.getLocationOrigin());
    if (src.origin !== windowOps.getLocationOrigin()) {
        console.warn('RemoteRenderer: history skipped: src is not same-origin');
        return null;
    }
    const remote = remoteHistoryTarget(options, src.pathname + src.search, partialName ? 'partial' : 'id');
    return writePartialHistory({mode, name, args: options.args, remote}, windowOps);
}

/** Tracks the elements a render owns while its request is in flight. */
interface TargetClaim {
    /** Cancels the render request when a newer render takes over. */
    controller: AbortController;
    /** Lists the patch targets owned by this render. */
    elements: HTMLElement[];
    /** Maps each target to the previous content key, if known. */
    shownBefore: Map<HTMLElement, string | undefined>;
    /** Identifies the patched content when it can be restored from history. */
    key: string | undefined;
}

/**
 * Identifies rendered content so a later history restore can reuse it.
 *
 * @param options - The render options.
 * @param origin - The page origin.
 * @returns The key, or undefined for a POST, whose form data the key cannot describe.
 */
function renderKeyFor(options: RemoteRenderOptions, origin: string): string | undefined {
    if (options.formData) {
        return undefined;
    }
    const src = new URL(options.src, origin);
    return remoteRenderKey(src.pathname + src.search, options.args);
}

/**
 * Records how to repeat a render on Back or Forward.
 *
 * @param options - The render options.
 * @param src - The same-origin path and query of the remote content.
 * @param by - Whether the target is found by `partial_name` or by `id`.
 * @returns The remote target to keep in history.
 */
function remoteHistoryTarget(options: RemoteRenderOptions, src: string, by: RemoteHistoryTarget['by']): RemoteHistoryTarget {
    const firstTarget = options.targets?.[0];
    return {
        src,
        by,
        querySelector: options.querySelector ?? firstTarget?.querySelector,
        patchMethod: options.patchMethod ?? firstTarget?.patchMethod,
        childrenOnly: options.childrenOnly ?? firstTarget?.childrenOnly
    };
}

/**
 * Takes ownership of the patch targets and aborts older renders of them.
 *
 * @param inFlightRenders - The render in flight for each target.
 * @param targets - The render's patch targets.
 * @param key - The key of what the targets show once the render is patched in.
 * @returns The claim.
 */
function claimTargets(
    inFlightRenders: WeakMap<HTMLElement, AbortController>,
    targets: PatchTarget[],
    key: string | undefined
): TargetClaim {
    const controller = new AbortController();
    const elements = targets.flatMap(target => target.patchLocation ? [target.patchLocation] : []);
    const shownBefore = new Map<HTMLElement, string | undefined>();
    for (const element of elements) {
        inFlightRenders.get(element)?.abort(new DOMException('Superseded by a newer render', 'AbortError'));
        inFlightRenders.set(element, controller);
        shownBefore.set(element, beginRemoteRender(element));
    }
    return {controller, elements, shownBefore, key};
}

/**
 * Records the content shown by each target the render still owns.
 * A newer render keeps ownership of any target it has claimed.
 *
 * @param inFlightRenders - The render in flight for each target.
 * @param claim - The render's claim.
 * @param outcome - How the render ended.
 */
function releaseTargets(inFlightRenders: WeakMap<HTMLElement, AbortController>, claim: TargetClaim, outcome: RenderOutcome): void {
    for (const element of claim.elements) {
        if (inFlightRenders.get(element) !== claim.controller) {
            continue;
        }
        inFlightRenders.delete(element);
        settleRemoteRender(element, outcome === 'patched' ? claim.key : claim.shownBefore.get(element));
    }
}

/** Supplies the services needed to fetch and patch a fragment. */
interface FetchAndPatchContext {
    /** Handles requests, response headers and page reloads. */
    fetchCtx: FetchContext;
    /** Supplies the DOM operations and lifecycle hooks for patches. */
    renderTargetDeps: ApplyRenderTargetsDeps;
    /** Parses the fragment HTML. */
    domOps: DOMOperations;
    /** Merges SVG sprites from the fragment. */
    spriteSheetManager: SpriteSheetManager;
    /** Loads the fragment's module scripts. */
    moduleLoader: ModuleLoader;
}

/**
 * Reports whether a newer render aborted this render.
 *
 * @param signal - The render's abort signal.
 * @returns Whether the render was aborted.
 */
function wasSuperseded(signal: AbortSignal): boolean {
    return signal.aborted;
}

/**
 * Fetches the fragment and patches the targets.
 *
 * @param ctx - The fetch and patch dependencies.
 * @param options - The fragment URL and patch settings.
 * @param fullUrl - The URL to fetch.
 * @param targets - The patch targets.
 * @param signal - Aborted when a newer render of the same target starts.
 * @returns How the render ended.
 */
async function fetchAndPatch(
    ctx: FetchAndPatchContext,
    options: RemoteRenderOptions,
    fullUrl: string,
    targets: PatchTarget[],
    signal: AbortSignal
): Promise<RenderOutcome> {
    let fragment: FragmentResult;
    try {
        fragment = await fetchFragment(fullUrl, options, ctx.fetchCtx, signal);
    } catch (error) {
        if (wasSuperseded(signal)) {
            return 'superseded';
        }
        console.error('RemoteRenderer: network error:', error);
        return 'failed';
    }
    if (wasSuperseded(signal)) {
        return 'superseded';
    }
    if (fragment.kind !== 'html') {
        return fragment.kind;
    }
    if (!fragment.html) {
        return 'failed';
    }

    const parsedDoc = ctx.domOps.parseHTML(fragment.html);
    ctx.spriteSheetManager.merge(parsedDoc.getElementById('sprite') as SVGSVGElement | null);
    processStyleBlocks(parsedDoc, ctx.domOps);

    await reloadCachedModules(parsedDoc, ctx.moduleLoader);
    if (wasSuperseded(signal)) {
        return 'superseded';
    }

    const rootElement = parsedDoc.querySelector('#app') ?? parsedDoc.documentElement;
    applyRenderTargets(targets, rootElement, options, ctx.renderTargetDeps);
    return 'patched';
}

/**
 * Creates a RemoteRenderer instance for fetching and patching remote content.
 *
 * @param deps - Required dependencies for remote rendering.
 * @returns A new RemoteRenderer instance.
 */
export function createRemoteRenderer(deps: RemoteRendererDependencies): RemoteRenderer {
    const {moduleLoader, spriteSheetManager, linkHeaderParser, onDOMUpdated, hookManager} = deps;
    const domOps = deps.domOps ?? browserDOMOperations;
    const windowOps = deps.windowOps ?? browserWindowOperations;
    const http = deps.http ?? browserHTTPOperations;
    const runtimeVersionGate = deps.runtimeVersionGate ?? browserRuntimeVersionGate;
    const fetchCtx: FetchContext = {linkHeaderParser, http, windowOps, runtimeVersionGate};
    const renderTargetDeps: ApplyRenderTargetsDeps = {onDOMUpdated, domOps, hookManager};
    const inFlightRenders = new WeakMap<HTMLElement, AbortController>();
    const patchCtx: FetchAndPatchContext = {fetchCtx, renderTargetDeps, domOps, spriteSheetManager, moduleLoader};

    /**
     * Fetches same-origin HTML and patches the configured targets.
     *
     * A newer render of the same target aborts the current render. A failed render undoes
     * its history write while that entry is still current.
     *
     * @param options - The fragment URL and patch targets.
     * @returns A promise for whether the render succeeded or was taken over by a newer
     * one.
     */
    async function render(options: RemoteRenderOptions): Promise<boolean> {
        const fullUrl = buildRemoteUrl(options.src, options.args ?? {});

        if (!isSameOriginUrl(fullUrl)) {
            console.error('RemoteRenderer: refusing cross-origin fragment:', fullUrl);
            return false;
        }

        const historyWrite = options.history ? recordRemoteHistory(options, options.history, windowOps) : null;
        const targets = buildTargetsList(options);
        const claim = claimTargets(inFlightRenders, targets, renderKeyFor(options, windowOps.getLocationOrigin()));

        let outcome: RenderOutcome = 'failed';
        try {
            outcome = await fetchAndPatch(patchCtx, options, fullUrl, targets, claim.controller.signal);
        } finally {
            releaseTargets(inFlightRenders, claim, outcome);
        }

        if (outcome === 'failed' && historyWrite) {
            undoPartialHistory(historyWrite, windowOps);
        }
        return outcome === 'patched' || outcome === 'superseded';
    }

    /**
     * Patches an HTML string directly into the DOM at the given CSS selector.
     *
     * @param htmlString - The HTML content to patch.
     * @param cssSelector - The CSS selector to locate both source and target elements.
     */
    function patchPartial(htmlString: string, cssSelector: string): void {
        const doc = domOps.parseHTML(htmlString);
        const newPartialEl = doc.querySelector(cssSelector);
        if (!newPartialEl) {
            console.warn(`RemoteRenderer: patchPartial - no element found for selector ${cssSelector}`);
            reportDiagnostic({kind: 'fragment-selector-not-found', name: cssSelector, source: 'patchPartial'});
            return;
        }
        const currentEl = domOps.querySelector(cssSelector);
        if (!currentEl) {
            console.warn(`RemoteRenderer: patchPartial - no existing element found for selector ${cssSelector}`);
            reportDiagnostic({kind: 'target-not-found', name: cssSelector, source: 'patchPartial'});
            return;
        }
        currentEl.replaceChildren(parseWithPageCSPToken(newPartialEl.innerHTML, currentEl.ownerDocument));
        onDOMUpdated(currentEl as HTMLElement);

        hookManager?.emit(HookEvent.PARTIAL_RENDER, {
            src: 'inline',
            patchLocation: cssSelector,
            timestamp: Date.now()
        });
    }

    return {render, patchPartial};
}
