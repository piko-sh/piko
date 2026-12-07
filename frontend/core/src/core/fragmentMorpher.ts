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

import {applyPageCSPTokenToTree} from '@/core/cspToken';

/**
 * The attribute that carries a Content Security Policy token. A morph never copies it from
 * a fragment, whose token belongs to another response, and never removes it from the live
 * page, whose token the browser has hidden.
 */
const CSP_TOKEN_ATTRIBUTE = 'nonce';

/** Node type constant for element nodes. */
const ELEMENT_NODE = 1;

/** Node type constant for text nodes. */
const TEXT_NODE = 3;

/** Node type constant for comment nodes. */
const COMMENT_NODE = 8;

/** Node type constant for document fragment nodes. */
const DOCUMENT_FRAGMENT_NODE = 11;

/** Reference to the document object, undefined in non-browser environments. */
const doc = typeof document === 'undefined' ? undefined : document;

/** Parents already reported as having duplicate keys among their children. */
const parentsWithReportedDuplicateKeys = new WeakSet<HTMLElement>();

/**
 * Walk an inserted subtree and force-upgrade any custom elements within it.
 *
 * @param node - The freshly inserted root node.
 */
function upgradeCustomElements(node: Node): void {
    if (typeof customElements === 'undefined' || typeof customElements.upgrade !== 'function') {
        return;
    }
    if (node.nodeType !== ELEMENT_NODE && node.nodeType !== DOCUMENT_FRAGMENT_NODE) {
        return;
    }
    customElements.upgrade(node);
}

/**
 * Key used to identify and match nodes during morphing.
 */
export type NodeKey = string | number | null;

/**
 * Configuration options for the fragment morpher.
 */
export interface MorphOptions {
    /** Custom function to extract a key from a node for matching. */
    getNodeKey?: (node: Node) => NodeKey;
    /** Called before a node is added. Return false to prevent addition. */
    onBeforeNodeAdded?: (node: Node) => Node | boolean;
    /** Called after a node has been added to the DOM. */
    onNodeAdded?: (node: Node) => void;
    /** Called before an element is updated. Return false to prevent update. */
    onBeforeElUpdated?: (fromEl: HTMLElement, toEl: HTMLElement) => boolean;
    /** Called after an element has been updated. */
    onElUpdated?: (el: HTMLElement) => void;
    /** Called before children of an element are updated. Return false to skip children. */
    onBeforeElChildrenUpdated?: (fromEl: HTMLElement, toEl: HTMLElement) => boolean;
    /** Called before a node is removed. Return false to prevent removal. */
    onBeforeNodeDiscarded?: (node: Node) => boolean;
    /** Called after a node has been removed from the DOM. */
    onNodeDiscarded?: (node: Node) => void;
    /** Initial preservation state: 'pk-refresh' to update, 'pk-no-refresh' to preserve. */
    initialState?: 'pk-refresh' | 'pk-no-refresh';
    /** Whether to morph only children, not the root element itself. */
    childrenOnly?: boolean;
    /** Preserve parent CSS scopes in partial attribute during morph (Level 1+). */
    preservePartialScopes?: boolean;
    /** For Level 2: only update these attributes, preserve all others. */
    ownedAttributes?: string[];
    /** Parent scopes to inherit for new nodes (computed from container). */
    _parentScopesToInherit?: string[];
}

/**
 * Synchronises a boolean attribute and its corresponding DOM property between two elements.
 *
 * @param fromEl - The live DOM element to update.
 * @param toEl - The target element containing the desired state.
 * @param name - The attribute/property name to synchronise.
 */
function syncBooleanAttrProp(fromEl: HTMLElement, toEl: HTMLElement, name: string) {
    const fromValue = (fromEl as unknown as Record<string, unknown>)[name];
    const toValue = (toEl as unknown as Record<string, unknown>)[name];
    if (fromValue !== toValue) {
        (fromEl as unknown as Record<string, unknown>)[name] = toValue;
        if (toValue) {
            fromEl.setAttribute(name, '');
        } else {
            fromEl.removeAttribute(name);
        }
    }
}

/** Handler function for synchronising element-specific state during morphing. */
type ElementHandler = (fromEl: HTMLElement, toEl: HTMLElement) => void;

/**
 * Synchronises input element state including checked, disabled, and value.
 *
 * @param fromEl - The live input element.
 * @param toEl - The target input element.
 */
function handleInput(fromEl: HTMLElement, toEl: HTMLElement): void {
    const from = fromEl as HTMLInputElement;
    const to = toEl as HTMLInputElement;
    syncBooleanAttrProp(from, to, 'checked');
    syncBooleanAttrProp(from, to, 'disabled');
    if (from !== doc?.activeElement && from.value !== to.value) {
        from.value = to.value;
    }
    if (from.type !== 'file' && !to.hasAttribute('value')) {
        from.removeAttribute('value');
    }
}

/**
 * Synchronises textarea element value.
 *
 * @param fromEl - The live textarea element.
 * @param toEl - The target textarea element.
 */
function handleTextarea(fromEl: HTMLElement, toEl: HTMLElement): void {
    const from = fromEl as HTMLTextAreaElement;
    const to = toEl as HTMLTextAreaElement;
    if (from.value !== to.value) {
        from.value = to.value;
    }
}

/**
 * Synchronises option element selected state.
 *
 * @param fromEl - The live option element.
 * @param toEl - The target option element.
 */
function handleOption(fromEl: HTMLElement, toEl: HTMLElement): void {
    syncBooleanAttrProp(fromEl, toEl, 'selected');
}

/**
 * Synchronises select element state including multiple mode and selected options.
 *
 * @param fromEl - The live select element.
 * @param toEl - The target select element.
 */
function handleSelect(fromEl: HTMLElement, toEl: HTMLElement): void {
    const from = fromEl as HTMLSelectElement;
    const to = toEl as HTMLSelectElement;
    if (from.multiple !== to.multiple) {
        from.multiple = to.multiple;
    }
    if (!from.multiple) {
        const selectedValue = (Array.from(to.options).find(o => o.selected))?.value;
        if (from.value !== selectedValue) {
            from.value = selectedValue ?? '';
        }
    } else {
        const selectedValues = new Set(Array.from(to.options).filter(o => o.selected).map(o => o.value));
        Array.from(from.options).forEach(o => {
            o.selected = selectedValues.has(o.value);
        });
    }
}

/**
 * Synchronises details element open/closed state.
 *
 * @param fromEl - The live details element.
 * @param toEl - The target details element.
 */
function handleDetails(fromEl: HTMLElement, toEl: HTMLElement): void {
    const from = fromEl as HTMLDetailsElement;
    const to = toEl as HTMLDetailsElement;
    if (from.open !== to.open) {
        from.open = to.open;
    }
}

/**
 * Synchronises media element state including src, paused, muted, loop, and volume.
 *
 * @param fromEl - The live audio or video element.
 * @param toEl - The target audio or video element.
 */
function handleMedia(fromEl: HTMLElement, toEl: HTMLElement): void {
    const from = fromEl as HTMLMediaElement;
    const to = toEl as HTMLMediaElement;
    if (from.src !== to.src) {
        from.src = to.src;
    }
    if (to.hasAttribute('paused') && !from.paused) {
        from.pause();
    } else if (!to.hasAttribute('paused') && from.paused) {
        if (to.hasAttribute('autoplay')) {
            from.play().catch((err: unknown) => {
                console.warn('[fragmentMorpher] Media play failed:', err);
            });
        }
    }
    if (from.muted !== to.hasAttribute('muted')) {
        from.muted = to.hasAttribute('muted');
    }
    if (from.loop !== to.hasAttribute('loop')) {
        from.loop = to.hasAttribute('loop');
    }
    const toVolume = to.getAttribute('volume');
    if (toVolume !== null && from.volume !== parseFloat(toVolume)) {
        from.volume = parseFloat(toVolume);
    }
}

/** Lookup table of element-specific state handlers keyed by tag name. */
const nativeSpecialElHandlers: Record<string, ElementHandler> = {
    INPUT: handleInput,
    TEXTAREA: handleTextarea,
    OPTION: handleOption,
    SELECT: handleSelect,
    DETAILS: handleDetails,
    AUDIO: handleMedia,
    VIDEO: handleMedia,
};

/**
 * Constructor shape for form-associated custom elements.
 */
interface FormAssociatedConstructor {
    /** Whether the custom element participates in form submission. */
    formAssociated?: boolean;
}

/**
 * Custom element with form-associated state properties.
 */
interface CustomElementWithState extends HTMLElement {
    /** The element's current value. */
    value?: unknown;
    /** Whether the element is checked. */
    checked?: boolean;
    /** Callback to re-synchronise form state after external mutation. */
    _updateFormState?: () => void;
}

/**
 * Checks whether an element is a form-associated custom element.
 *
 * @param el - The element to check.
 * @returns True if the element's constructor declares formAssociated.
 */
function isFormAssociated(el: HTMLElement): boolean {
    return (el.constructor as FormAssociatedConstructor).formAssociated ?? false;
}

/**
 * Synchronises value and checked state for form-associated custom elements.
 *
 * @param fromEl - The live custom element.
 * @param toEl - The target custom element.
 */
function syncCustomElementState(fromEl: HTMLElement, toEl: HTMLElement) {
    const fromElWithState = fromEl as CustomElementWithState;
    const toElWithState = toEl as CustomElementWithState;

    if ('value' in toElWithState && fromElWithState.value !== toElWithState.value) {
        fromElWithState.value = toElWithState.value;
    }
    if ('checked' in toElWithState && fromElWithState.checked !== toElWithState.checked) {
        fromElWithState.checked = toElWithState.checked;
    }
    if (typeof fromElWithState._updateFormState === 'function') {
        fromElWithState._updateFormState();
    }
}

/**
 * Parses an HTML string into a DOM node or document fragment.
 *
 * @param html - The HTML string to parse.
 * @returns A single child node or a document fragment containing all children.
 */
function toElement(html: string): Node {
    if (!doc) {
        throw new Error("PartialMorpher requires a document environment.");
    }
    const template = doc.createElement('template');
    template.innerHTML = html.trim();

    const firstChild = template.content.firstChild;
    if (template.content.childNodes.length === 1 && firstChild) {
        return firstChild;
    }

    return template.content;
}

/**
 * Checks whether two nodes have the same node name.
 *
 * @param fromEl - The first node.
 * @param toEl - The second node.
 * @returns True if both nodes share the same nodeName.
 */
function compareNodeNames(fromEl: Node, toEl: Node): boolean {
    return fromEl.nodeName === toEl.nodeName;
}

/**
 * Default node key extractor that uses the element's id attribute.
 *
 * @param node - The node to extract a key from.
 * @returns The element id, or null for non-element nodes or elements without an id.
 */
function defaultGetNodeKey(node: Node): NodeKey {
    if (node.nodeType === ELEMENT_NODE) {
        const id = (node as HTMLElement).id;
        return id || null;
    }
    return null;
}

/**
 * Extracts parent scopes from a partial attribute value.
 * The partial attribute contains space-separated scope IDs where
 * the first value is self and the rest are parent scopes.
 *
 * @param partialAttr - The partial attribute value.
 * @returns The parent scope IDs (everything after the first value).
 */
function extractParentScopes(partialAttr: string): string[] {
    return partialAttr.trim().split(/\s+/).slice(1);
}

/**
 * Merges a self scope with parent scopes into a partial attribute value.
 *
 * @param selfScope - The element's own scope ID.
 * @param parentScopes - The parent scope IDs to append.
 * @returns The combined partial attribute value.
 */
function mergePartialScopes(selfScope: string, parentScopes: string[]): string {
    if (parentScopes.length === 0) {
        return selfScope;
    }
    return [selfScope, ...parentScopes].join(' ');
}

/**
 * Applies parent scopes to all elements with partial attributes in a node tree.
 * Ensures new nodes inherit the parent context when added to the DOM.
 *
 * @param node - The root node of the tree to process.
 * @param parentScopes - The parent scope IDs to apply.
 */
function applyParentScopesToTree(node: Node, parentScopes: string[]): void {
    if (parentScopes.length === 0) {
        return;
    }

    if (node.nodeType === ELEMENT_NODE) {
        const el = node as HTMLElement;
        const currentPartial = el.getAttribute('partial');
        if (currentPartial) {
            const selfScope = currentPartial.trim().split(/\s+/)[0];
            if (selfScope) {
                el.setAttribute('partial', mergePartialScopes(selfScope, parentScopes));
            }
        }
    }

    for (const child of Array.from(node.childNodes)) {
        applyParentScopesToTree(child, parentScopes);
    }
}

/**
 * Extracts parent scopes from existing children of a container.
 * Finds the first child with a partial attribute and extracts its parent scopes,
 * which represent the full context chain that new children should inherit.
 *
 * Excludes slotted content (elements with [slot] attribute) because they belong
 * to the parent page's scope context and should not influence scope inheritance
 * for dynamically loaded content.
 *
 * @param container - The container element to inspect.
 * @returns The parent scope IDs from the first matching child.
 */
function extractParentScopesFromChildren(container: HTMLElement): string[] {
    const childWithPartial = container.querySelector('[partial]:not([slot])');
    const partialAttr = childWithPartial?.getAttribute('partial');
    if (partialAttr) {
        return extractParentScopes(partialAttr);
    }
    if (container.hasAttribute('partial_name') || container.hasAttribute('partial_src')) {
        const containerPartial = container.getAttribute('partial');
        if (containerPartial) {
            return extractParentScopes(containerPartial);
        }
    }
    return [];
}

/**
 * Splits a partial attribute value into its scope IDs.
 *
 * @param partialAttr - The partial attribute value.
 * @returns The scope IDs in their original order.
 */
function splitScopes(partialAttr: string): string[] {
    return partialAttr.trim().split(/\s+/);
}

/**
 * Checks whether a scope list holds every scope of another list.
 *
 * @param scopes - The scope list to search.
 * @param requiredScopes - The scopes that must all be present.
 * @returns True if every required scope is in the list.
 */
function containsAllScopes(scopes: string[], requiredScopes: string[]): boolean {
    return requiredScopes.every(scope => scopes.includes(scope));
}

/**
 * Checks whether a different partial or page rendered the target node.
 *
 * The partial attribute lists the scopes of the partial or page that rendered an
 * element. A partial fetched on its own can list fewer parent scopes than the same
 * element inside the page, so the two count as the same source when one list holds
 * every scope of the other. A node without scopes always counts as the same source.
 *
 * @param from - The live node.
 * @param to - The target node.
 * @returns True if the two nodes come from different partials or pages.
 */
function isRenderedByOtherScope(from: Node, to: Node): boolean {
    if (from.nodeType !== ELEMENT_NODE || to.nodeType !== ELEMENT_NODE) {
        return false;
    }
    const fromPartial = (from as HTMLElement).getAttribute('partial')?.trim();
    const toPartial = (to as HTMLElement).getAttribute('partial')?.trim();
    if (!fromPartial || !toPartial || fromPartial === toPartial) {
        return false;
    }
    const fromScopes = splitScopes(fromPartial);
    const toScopes = splitScopes(toPartial);
    return !containsAllScopes(fromScopes, toScopes) && !containsAllScopes(toScopes, fromScopes);
}

/**
 * A component host that can say which of its attributes it added from its own state.
 * The component runtime's elements have this method.
 */
interface SelfAddedAttributeHost {
    /** Reports whether the component added the attribute, so no markup set it. */
    hasSelfAddedAttribute(attributeName: string): boolean;
}

/**
 * Checks whether a component added an attribute from its own state.
 *
 * The server never renders such an attribute, so its absence from the target is not a
 * change. Removing it would reset the component's state, for example turning a boolean
 * property that defaults to true into false.
 *
 * @param element - The live element.
 * @param attributeName - The attribute to check.
 * @returns True if the element's component added the attribute itself.
 */
function isSelfAddedByComponent(element: HTMLElement, attributeName: string): boolean {
    const host = element as Partial<SelfAddedAttributeHost>;
    return typeof host.hasSelfAddedAttribute === 'function' && host.hasSelfAddedAttribute(attributeName);
}

/** Attribute name used to mark attributes that should be preserved during morphing. */
const PRESERVE_ATTR_NAME = 'pk-no-refresh-attrs';

/**
 * Context for attribute morphing operations.
 */
interface MorphAttrsContext {
    /** Attribute names that should not be modified during morphing. */
    preservedAttrs: string[];
    /** Attribute names owned by this morph level (only these are updated). */
    ownedAttrs: string[] | undefined;
    /** Whether owned-attributes mode is active. */
    isOwnedMode: boolean;
    /** Whether partial scope preservation has already been handled. */
    partialScopeHandled: boolean;
}

/**
 * Builds the list of attribute names preserved via pk-no-refresh-attrs.
 *
 * @param fromEl - The element to read the preservation list from.
 * @returns The list of attribute names to preserve.
 */
function buildPreservedAttrsList(fromEl: HTMLElement): string[] {
    const preserved = fromEl.getAttribute(PRESERVE_ATTR_NAME)?.split(',').map(s => s.trim()) ?? [];
    if (fromEl.hasAttribute(PRESERVE_ATTR_NAME)) {
        preserved.push(PRESERVE_ATTR_NAME);
    }
    return preserved;
}

/**
 * Handles partial scope preservation by merging parent scopes from the live element
 * with the self scope from the target element.
 *
 * @param fromEl - The live DOM element.
 * @param toEl - The target element with the new self scope.
 * @param options - Morph options controlling scope preservation.
 * @returns True if partial scope was handled, false otherwise.
 */
function handlePartialScopePreservation(
    fromEl: HTMLElement,
    toEl: HTMLElement,
    options: MorphOptions | undefined
): boolean {
    if (!options?.preservePartialScopes) {
        return false;
    }
    const existingPartial = fromEl.getAttribute('partial');
    const newPartial = toEl.getAttribute('partial');
    if (!existingPartial || !newPartial) {
        return false;
    }
    const parentScopes = extractParentScopes(existingPartial);
    const selfScope = newPartial.trim().split(/\s+/)[0];
    if (!selfScope) {
        return false;
    }
    fromEl.setAttribute('partial', mergePartialScopes(selfScope, parentScopes));
    return true;
}

/**
 * Determines whether an attribute update should be skipped.
 *
 * @param attrName - The attribute name to check.
 * @param ctx - The morph attributes context.
 * @returns True if the attribute should not be updated.
 */
function shouldSkipAttrUpdate(attrName: string, ctx: MorphAttrsContext): boolean {
    if (attrName === CSP_TOKEN_ATTRIBUTE) {
        return true;
    }
    if (attrName === 'pk-ev-bound' || attrName === 'pk-sync-bound') {
        return true;
    }
    if (ctx.partialScopeHandled && attrName === 'partial') {
        return true;
    }
    if (ctx.preservedAttrs.includes(attrName)) {
        return true;
    }
    if (ctx.isOwnedMode && ctx.ownedAttrs && !ctx.ownedAttrs.includes(attrName)) {
        return true;
    }
    return false;
}

/**
 * Copies attributes from the target element to the live element, skipping preserved ones.
 *
 * @param fromEl - The live DOM element to update.
 * @param toEl - The target element containing desired attributes.
 * @param ctx - The morph attributes context.
 */
function syncToAttrs(fromEl: HTMLElement, toEl: HTMLElement, ctx: MorphAttrsContext): void {
    for (const toAttr of Array.from(toEl.attributes)) {
        if (shouldSkipAttrUpdate(toAttr.name, ctx)) {
            continue;
        }
        if (fromEl.getAttributeNS(toAttr.namespaceURI, toAttr.localName) !== toAttr.value) {
            if (toAttr.namespaceURI) {
                fromEl.setAttributeNS(toAttr.namespaceURI, toAttr.name, toAttr.value);
            } else {
                fromEl.setAttribute(toAttr.name, toAttr.value);
            }
        }
    }
}

/**
 * Checks whether a live attribute stays even when the target element does not have it.
 *
 * @param fromEl - The live DOM element.
 * @param attrName - The live attribute's name.
 * @param ctx - The morph attributes context.
 * @returns True if the attribute must not be removed.
 */
function keepsLiveAttr(fromEl: HTMLElement, attrName: string, ctx: MorphAttrsContext): boolean {
    if (attrName === CSP_TOKEN_ATTRIBUTE) {
        return true;
    }
    if (attrName === 'pk-ev-bound' || attrName === 'pk-sync-bound') {
        return true;
    }
    if (ctx.partialScopeHandled && attrName === 'partial') {
        return true;
    }
    if (ctx.preservedAttrs.includes(attrName)) {
        return true;
    }
    return isSelfAddedByComponent(fromEl, attrName);
}

/**
 * Removes attributes from the live element that are not present on the target element.
 *
 * @param fromEl - The live DOM element.
 * @param toEl - The target element.
 * @param ctx - The morph attributes context.
 */
function removeStaleAttrs(fromEl: HTMLElement, toEl: HTMLElement, ctx: MorphAttrsContext): void {
    for (const fromAttr of Array.from(fromEl.attributes)) {
        if (keepsLiveAttr(fromEl, fromAttr.name, ctx)) {
            continue;
        }
        if (!toEl.hasAttributeNS(fromAttr.namespaceURI, fromAttr.localName)) {
            fromEl.removeAttributeNS(fromAttr.namespaceURI, fromAttr.localName);
        }
    }
}

/**
 * Synchronises all attributes from the target element onto the live element.
 *
 * @param fromEl - The live DOM element.
 * @param toEl - The target element.
 * @param options - Morph options controlling scope preservation and owned attributes.
 */
function morphAttrs(fromEl: HTMLElement, toEl: HTMLElement, options?: MorphOptions): void {
    const ownedAttrs = options?.ownedAttributes;
    const ctx: MorphAttrsContext = {
        preservedAttrs: buildPreservedAttrsList(fromEl),
        ownedAttrs,
        isOwnedMode: Boolean(ownedAttrs && ownedAttrs.length > 0),
        partialScopeHandled: handlePartialScopePreservation(fromEl, toEl, options)
    };

    syncToAttrs(fromEl, toEl, ctx);

    if (!ctx.isOwnedMode) {
        removeStaleAttrs(fromEl, toEl, ctx);
    }
}

/**
 * Determine whether a node is significant for morphing purposes.
 * Only non-standard node types (e.g. processing instructions) are insignificant.
 *
 * @param node - The node to check.
 * @returns True if the node should participate in morphing.
 */
function isSignificantNode(node: Node): boolean {
    return node.nodeType === ELEMENT_NODE
        || node.nodeType === TEXT_NODE
        || node.nodeType === COMMENT_NODE;
}

/**
 * Warn the first time two children of a parent claim the same key.
 *
 * @param parent - The element whose children collided.
 * @param key - The duplicated key.
 */
function warnDuplicateKey(parent: HTMLElement, key: NonNullable<NodeKey>): void {
    if (parentsWithReportedDuplicateKeys.has(parent)) {
        return;
    }
    parentsWithReportedDuplicateKeys.add(parent);
    console.warn(
        `[fragmentMorpher] duplicate key "${key}" among sibling nodes. Morphing will pair ` +
        `them by document order, but keys should be unique - check the p-key expression ` +
        `for this list.`,
        parent
    );
}

/**
 * Build keyed and unkeyed maps from the existing children of an element,
 * skipping whitespace-only text nodes and non-standard node types.
 *
 * @param fromEl - The parent element whose children are indexed.
 * @param getNodeKey - The key extractor function.
 * @returns An object containing the keyed map and the unkeyed array.
 */
function buildFromNodeMaps(
    fromEl: HTMLElement,
    getNodeKey: (node: Node) => NodeKey
): { fromNodesByKey: Map<NodeKey, Node[]>; unkeyedFromNodes: Node[] } {
    const fromNodesByKey = new Map<NodeKey, Node[]>();
    const unkeyedFromNodes: Node[] = [];

    for (const child of Array.from(fromEl.childNodes)) {
        if (!isSignificantNode(child)) {
            continue;
        }
        const key = getNodeKey(child) as NodeKey;
        if (key === null) {
            unkeyedFromNodes.push(child);
            continue;
        }
        const existing = fromNodesByKey.get(key);
        if (existing) {
            existing.push(child);
            warnDuplicateKey(fromEl, key);
        } else {
            fromNodesByKey.set(key, [child]);
        }
    }

    return {fromNodesByKey, unkeyedFromNodes};
}

/**
 * Discard from-nodes that were not matched during the child morph pass,
 * invoking lifecycle hooks before and after removal.
 *
 * @param fromNodesByKey - The keyed nodes that remain unmatched.
 * @param unkeyedFromNodes - The unkeyed nodes array.
 * @param unkeyedFromIndex - The current index into the unkeyed array.
 * @param options - The morph configuration options.
 */
function discardUnmatchedNodes(
    fromNodesByKey: Map<NodeKey, Node[]>,
    unkeyedFromNodes: Node[],
    unkeyedFromIndex: number,
    skippedUnkeyed: Node[],
    options: MorphOptions
): void {
    const discard = (nodeToDiscard: Node) => {
        if (!nodeToDiscard.parentNode) {
            return;
        }
        if (options.onBeforeNodeDiscarded?.(nodeToDiscard) !== false) {
            nodeToDiscard.parentNode.removeChild(nodeToDiscard);
            options.onNodeDiscarded?.(nodeToDiscard);
        }
    };

    fromNodesByKey.forEach(nodes => nodes.forEach(discard));
    for (const skipped of skippedUnkeyed) {
        discard(skipped);
    }
    for (let i = unkeyedFromIndex; i < unkeyedFromNodes.length; i++) {
        discard(unkeyedFromNodes[i]);
    }
}

/**
 * State tracked across the child-matching loop.
 */
interface ChildMatchState {
    /** The keyed from-nodes, in document order. */
    fromNodesByKey: Map<NodeKey, Node[]>;
    /** The unkeyed from-nodes array. */
    unkeyedFromNodes: Node[];
    /** Current index into the unkeyed array. */
    unkeyedFromIndex: number;
    /** Unkeyed entries that were skipped past during matching and need to be discarded. */
    skippedUnkeyed: Node[];
    /** toKeys reserves target keys during positional matching. */
    toKeys: Set<NodeKey>;
    /** Counts unmatched unkeyed targets by tag. */
    remainingUnkeyedToByName: Map<string, number>;
}

/**
 * Claims a live node for the target child.
 *
 * @param toChild - The target child node to match.
 * @param cursor - The first live element at or after the current position.
 * @param state - The mutable match state.
 * @param getNodeKey - The key extractor function.
 * @returns The matched from-node, or null if no match was found.
 */
function findFromMatch(
    toChild: Node,
    cursor: Node | null,
    state: ChildMatchState,
    getNodeKey: (node: Node) => NodeKey
): Node | null {
    const toKey = getNodeKey(toChild) as NodeKey;

    if (toKey !== null) {
        const matches = state.fromNodesByKey.get(toKey);
        if (matches && matches.length > 0) {
            const match = matches.shift() as Node;
            if (matches.length === 0) {
                state.fromNodesByKey.delete(toKey);
            }
            return match;
        }
        return toChild.nodeType === ELEMENT_NODE ? takeUnkeyedCursor(toChild, cursor, state) : null;
    }

    if (toChild.nodeType === ELEMENT_NODE) {
        const tagName = toChild.nodeName.toUpperCase();
        const remaining = state.remainingUnkeyedToByName.get(tagName) ?? 0;
        if (remaining > 1) {
            state.remainingUnkeyedToByName.set(tagName, remaining - 1);
        } else {
            state.remainingUnkeyedToByName.delete(tagName);
        }
    }

    for (let i = state.unkeyedFromIndex; i < state.unkeyedFromNodes.length; i++) {
        const potentialMatch = state.unkeyedFromNodes[i];
        if (compareNodeNames(potentialMatch, toChild)) {
            for (let j = state.unkeyedFromIndex; j < i; j++) {
                state.skippedUnkeyed.push(state.unkeyedFromNodes[j]);
            }
            state.unkeyedFromIndex = i + 1;
            return potentialMatch;
        }
    }

    return toChild.nodeType === ELEMENT_NODE ? takeUnclaimedKeyedCursor(toChild, cursor, state, getNodeKey) : null;
}

/**
 * Checks whether taking the cursor leaves enough unkeyed
 * elements of its tag for later targets.
 *
 * @param state - The mutable match state.
 * @param cursor - The live element candidate.
 * @param neededCount - Number of later unmatched unkeyed target elements of the same tag.
 * @returns True when taking cursor still leaves enough matching unkeyed live elements.
 */
function hasSurplusUnkeyedFromNodes(state: ChildMatchState, cursor: Node, neededCount: number): boolean {
    let availableFromCount = 0;
    for (let i = state.unkeyedFromIndex; i < state.unkeyedFromNodes.length; i++) {
        if (!compareNodeNames(state.unkeyedFromNodes[i], cursor)) {
            continue;
        }
        availableFromCount++;
        if (availableFromCount > neededCount) {
            return true;
        }
    }
    return false;
}

/**
 * Claims an unkeyed element for a target whose key has no match.
 * The tag and partial must match, and enough unkeyed nodes must remain for later targets.
 *
 * @param toChild - The target element that found no keyed match.
 * @param cursor - The live element at the current position.
 * @param state - The mutable match state.
 * @returns The cursor element when it is taken, or null.
 */
function takeUnkeyedCursor(toChild: Node, cursor: Node | null, state: ChildMatchState): Node | null {
    if (cursor === null || !compareNodeNames(toChild, cursor) || !sharesPartial(toChild, cursor)) {
        return null;
    }
    const index = state.unkeyedFromNodes.indexOf(cursor, state.unkeyedFromIndex);
    if (index < 0) {
        return null;
    }
    const tagName = cursor.nodeName.toUpperCase();
    const remainingTargetCount = state.remainingUnkeyedToByName.get(tagName) ?? 0;
    if (remainingTargetCount > 0 && !hasSurplusUnkeyedFromNodes(state, cursor, remainingTargetCount)) {
        return null;
    }
    state.unkeyedFromNodes.splice(index, 1);
    return cursor;
}

/**
 * Claims a keyed element for an unmatched unkeyed target.
 * The tag and partial must match, and no target child may use the key.
 *
 * @param toChild - The target element that found no unkeyed match.
 * @param cursor - The live element at the current position.
 * @param state - The mutable match state.
 * @param getNodeKey - The key extractor function.
 * @returns The cursor element when it is taken, or null.
 */
function takeUnclaimedKeyedCursor(
    toChild: Node,
    cursor: Node | null,
    state: ChildMatchState,
    getNodeKey: (node: Node) => NodeKey
): Node | null {
    if (cursor === null || !compareNodeNames(toChild, cursor) || !sharesPartial(toChild, cursor)) {
        return null;
    }
    const cursorKey = getNodeKey(cursor) as NodeKey;
    if (cursorKey === null || state.toKeys.has(cursorKey)) {
        return null;
    }
    const matches = state.fromNodesByKey.get(cursorKey);
    const index = matches ? matches.indexOf(cursor) : -1;
    if (!matches || index < 0) {
        return null;
    }
    matches.splice(index, 1);
    if (matches.length === 0) {
        state.fromNodesByKey.delete(cursorKey);
    }
    return cursor;
}

/**
 * Reports whether both nodes belong to the same named partial or neither
 * does.
 *
 * @param first - One element.
 * @param second - The other element.
 * @returns True when both carry the same partial_name, or neither carries one.
 */
function sharesPartial(first: Node, second: Node): boolean {
    return (first as Element).getAttribute('partial_name') === (second as Element).getAttribute('partial_name');
}

/**
 * Finds the first element at or after `node` among its siblings.
 *
 * @param node - The node to start from.
 * @returns The element, or null when there is none.
 */
function nextElement(node: Node | null): Node | null {
    let current = node;
    while (current && current.nodeType !== ELEMENT_NODE) {
        current = current.nextSibling;
    }
    return current;
}

/**
 * Collects target keys and counts unkeyed children by tag.
 *
 * @param toEl - The target parent element.
 * @param getNodeKey - The key extractor function.
 * @returns The keys in use and counts of unkeyed element targets by tag name.
 */
function collectToChildInfo(
    toEl: HTMLElement,
    getNodeKey: (node: Node) => NodeKey
): {toKeys: Set<NodeKey>; remainingUnkeyedToByName: Map<string, number>} {
    const toKeys = new Set<NodeKey>();
    const remainingUnkeyedToByName = new Map<string, number>();
    for (const child of Array.from(toEl.childNodes)) {
        if (!isSignificantNode(child)) {
            continue;
        }
        const key = getNodeKey(child) as NodeKey;
        if (key !== null) {
            toKeys.add(key);
        } else if (child.nodeType === ELEMENT_NODE) {
            const name = child.nodeName.toUpperCase();
            remainingUnkeyedToByName.set(name, (remainingUnkeyedToByName.get(name) ?? 0) + 1);
        }
    }
    return {toKeys, remainingUnkeyedToByName};
}

/**
 * Recursively morphs children of the source element to match the target element.
 *
 * @param fromEl - The live parent element whose children are being morphed.
 * @param toEl - The target parent element with the desired child structure.
 * @param isParentPreserved - Whether the parent element is in a preserved (pk-no-refresh) state.
 * @param options - Morph configuration options.
 */
function morphChildren(fromEl: HTMLElement, toEl: HTMLElement, isParentPreserved: boolean, options: MorphOptions) {
    const getNodeKey = options.getNodeKey ?? defaultGetNodeKey;
    const {fromNodesByKey, unkeyedFromNodes} = buildFromNodeMaps(fromEl, getNodeKey);
    const {toKeys, remainingUnkeyedToByName} = collectToChildInfo(toEl, getNodeKey);
    const state: ChildMatchState = {
        fromNodesByKey,
        unkeyedFromNodes,
        unkeyedFromIndex: 0,
        skippedUnkeyed: [],
        toKeys,
        remainingUnkeyedToByName,
    };

    let fromChild = fromEl.firstChild;

    const advanceFromPointer = () => {
        while (fromChild && !isSignificantNode(fromChild)) {
            fromChild = fromChild.nextSibling;
        }
    };

    for (const toChild of Array.from(toEl.childNodes)) {
        if (!isSignificantNode(toChild)) {
            continue;
        }

        const fromMatch = findFromMatch(toChild, nextElement(fromChild), state, getNodeKey);

        if (fromMatch) {
            const cursorWasMatch = fromChild === fromMatch;
            const morphedNode = morphMatchedChild(fromMatch, toChild, isParentPreserved, options);

            if (cursorWasMatch) {
                fromChild = morphedNode.nextSibling;
                advanceFromPointer();
                continue;
            }

            advanceFromPointer();
            if (fromChild !== morphedNode) {
                fromEl.insertBefore(morphedNode, fromChild);
            } else {
                fromChild = fromChild.nextSibling;
            }
        } else {
            const insertBefore = fromChild;
            addTargetNode(toChild, options, newNode => {
                fromEl.insertBefore(newNode, insertBefore);
            });
        }
    }

    discardUnmatchedNodes(fromNodesByKey, unkeyedFromNodes, state.unkeyedFromIndex, state.skippedUnkeyed, options);
}

/**
 * Morph an element node by resolving its preservation state, syncing attributes
 * and special-element state, then recursively morphing children.
 *
 * @param fromEl - The live DOM element.
 * @param toEl - The target element.
 * @param isParentPreserved - Whether the parent is in a preserved state.
 * @param currentOptions - The morph configuration options.
 * @returns The live element after morphing.
 */
function morphElementNode(
    fromEl: HTMLElement,
    toEl: HTMLElement,
    isParentPreserved: boolean,
    currentOptions: MorphOptions
): HTMLElement {
    let preserveEl;
    if (fromEl.hasAttribute('pk-refresh')) {
        preserveEl = false;
    } else if (fromEl.hasAttribute('pk-no-refresh')) {
        preserveEl = true;
    } else {
        preserveEl = isParentPreserved;
    }

    if (!preserveEl) {
        if (currentOptions.onBeforeElUpdated?.(fromEl, toEl) !== false) {
            morphAttrs(fromEl, toEl, currentOptions);
        }

        const nativeHandler = nativeSpecialElHandlers[fromEl.nodeName.toUpperCase()] as ElementHandler | undefined;
        if (nativeHandler) {
            nativeHandler(fromEl, toEl);
        } else if (isFormAssociated(fromEl)) {
            syncCustomElementState(fromEl, toEl);
        }
    }

    if (currentOptions.onBeforeElChildrenUpdated?.(fromEl, toEl) !== false) {
        morphChildren(fromEl, toEl, preserveEl, currentOptions);
    }

    if (!preserveEl && currentOptions.onElUpdated) {
        currentOptions.onElUpdated(fromEl);
    }

    return fromEl;
}

/**
 * Replace a node whose type or name differs from the target, invoking
 * the appropriate lifecycle hooks.
 *
 * @param from - The live DOM node to replace.
 * @param to - The target node providing the replacement content.
 * @param currentOptions - The morph configuration options.
 * @returns The replacement node, or the original if the hook prevented it.
 */
function replaceIncompatibleNode(from: Node, to: Node, currentOptions: MorphOptions): Node {
    const replacement = addTargetNode(to, currentOptions, newNode => {
        from.parentNode?.replaceChild(newNode, from);
        currentOptions.onNodeDiscarded?.(from);
    });
    return replacement ?? from;
}

/**
 * Copies a target node into the live DOM, for both new and replaced nodes.
 *
 * The copy's script, style and module preload elements get the page's CSP token in place
 * of any token the fragment carried. The copy inherits the parent partial scopes, the
 * onBeforeNodeAdded hook can stop it, and once it is in place its custom elements are
 * upgraded and onNodeAdded runs.
 *
 * @param to - The target node to copy.
 * @param options - Morph configuration options.
 * @param insert - Puts the copy into the live DOM.
 * @returns The copy, or null when onBeforeNodeAdded stopped it.
 */
function addTargetNode(to: Node, options: MorphOptions, insert: (newNode: Node) => void): Node | null {
    const newNode = to.cloneNode(true);
    if (doc) {
        applyPageCSPTokenToTree(newNode, doc);
    }
    if (options._parentScopesToInherit) {
        applyParentScopesToTree(newNode, options._parentScopesToInherit);
    }
    if (options.onBeforeNodeAdded?.(newNode) === false) {
        return null;
    }
    insert(newNode);
    upgradeCustomElements(newNode);
    options.onNodeAdded?.(newNode);
    return newNode;
}

/**
 * Morphs a single node to match a target node, handling type changes, text updates,
 * attribute syncs, and recursive child morphing.
 *
 * @param from - The live DOM node.
 * @param to - The target node.
 * @param isParentPreserved - Whether the parent is in a preserved state.
 * @param currentOptions - Morph configuration options.
 * @returns The resulting node (may be replaced if types differ).
 */
function morphNode(from: Node, to: Node, isParentPreserved: boolean, currentOptions: MorphOptions): Node {
    if (currentOptions.onBeforeNodeDiscarded?.(from) === false) {
        return from;
    }

    if (from.nodeType === ELEMENT_NODE && to.nodeType === DOCUMENT_FRAGMENT_NODE) {
        morphChildren(from as HTMLElement, to as HTMLElement, isParentPreserved, currentOptions);
        return from;
    }

    if (from.nodeType !== to.nodeType || !compareNodeNames(from, to)) {
        return replaceIncompatibleNode(from, to, currentOptions);
    }

    if (from.nodeType === TEXT_NODE || from.nodeType === COMMENT_NODE) {
        if (!isParentPreserved && from.nodeValue !== to.nodeValue) {
            from.nodeValue = to.nodeValue;
        }
        return from;
    }

    return morphElementNode(from as HTMLElement, to as HTMLElement, isParentPreserved, currentOptions);
}

/**
 * Checks whether a matched child must be replaced instead of morphed.
 *
 * A morph that preserves partial scopes reloads the same partial and merges the
 * partial attribute itself, so only other morphs, such as page navigation, replace
 * children that a different partial or page rendered.
 *
 * @param from - The matched live node.
 * @param to - The target node.
 * @param currentOptions - Morph configuration options.
 * @returns True if the live node must be replaced.
 */
function mustReplaceMatch(from: Node, to: Node, currentOptions: MorphOptions): boolean {
    if (currentOptions.preservePartialScopes) {
        return false;
    }
    return isRenderedByOtherScope(from, to);
}

/**
 * Morphs a matched child, or replaces it when a different partial or page rendered
 * the target. Patching such an element in place would keep its listeners and
 * component state, and its components would never disconnect or connect again.
 *
 * @param from - The matched live node.
 * @param to - The target node.
 * @param isParentPreserved - Whether the parent is in a preserved state.
 * @param currentOptions - Morph configuration options.
 * @returns The resulting node, which is a new node when the live one was replaced.
 */
function morphMatchedChild(from: Node, to: Node, isParentPreserved: boolean, currentOptions: MorphOptions): Node {
    if (!mustReplaceMatch(from, to, currentOptions)) {
        return morphNode(from, to, isParentPreserved, currentOptions);
    }
    if (currentOptions.onBeforeNodeDiscarded?.(from) === false) {
        return from;
    }
    return replaceIncompatibleNode(from, to, currentOptions);
}

/**
 * Captures the currently focused element and its key for later restoration.
 *
 * @param fromNode - The container to check for focused descendants.
 * @param getNodeKey - Key extractor function.
 * @returns The active element and its key, or null key if not focused within the container.
 */
function captureActiveElementKey(
    fromNode: HTMLElement,
    getNodeKey: (node: Node) => NodeKey
): { activeEl: HTMLElement | null; key: NodeKey } {
    const activeEl = doc?.activeElement as HTMLElement | null;
    const key = (activeEl && fromNode.contains(activeEl)) ? getNodeKey(activeEl) : null;
    return {activeEl, key};
}

/**
 * Builds effective morph options by computing parent scopes from existing children.
 *
 * @param fromNode - The container element.
 * @param options - The original morph options.
 * @returns The options with _parentScopesToInherit populated if applicable.
 */
function buildEffectiveOptions(fromNode: HTMLElement, options: MorphOptions): MorphOptions {
    if (!options.preservePartialScopes || options._parentScopesToInherit) {
        return options;
    }
    const parentScopes = extractParentScopesFromChildren(fromNode);
    if (parentScopes.length === 0) {
        return options;
    }
    return {...options, _parentScopesToInherit: parentScopes};
}

/**
 * Performs the morph operation, dispatching to childrenOnly or full node morphing.
 *
 * @param fromNode - The live DOM element to morph.
 * @param toNode - The target node structure.
 * @param options - Morph configuration options.
 */
function performMorph(
    fromNode: HTMLElement,
    toNode: Node,
    options: MorphOptions
): void {
    const initialPreserve = options.initialState === 'pk-no-refresh';

    if (options.childrenOnly) {
        const containerPreserved = fromNode.hasAttribute('pk-no-refresh') ||
            (initialPreserve && !fromNode.hasAttribute('pk-refresh'));
        morphChildren(fromNode, toNode as HTMLElement, containerPreserved, options);
    } else {
        morphNode(fromNode, toNode, initialPreserve, options);
    }
}

/**
 * Morphs a DOM element to match a target structure with optional preservation.
 *
 * Performs efficient DOM diffing and patching, preserving elements marked with
 * pk-no-refresh and updating elements marked with pk-refresh. A child that a
 * different partial or page rendered is replaced, not patched, unless
 * preservePartialScopes is set. This check does not apply to fromNode itself.
 *
 * @param fromNode - The existing DOM element to morph.
 * @param toNodeOrHTML - The target structure as a Node or HTML string.
 * @param options - Configuration options for the morph operation.
 */
export default function fragmentMorpher(
    fromNode: HTMLElement | null,
    toNodeOrHTML: Node | string | null,
    options: MorphOptions = {}
): void {
    if (!fromNode || !toNodeOrHTML) {
        return;
    }

    const toNode = typeof toNodeOrHTML === 'string' ? toElement(toNodeOrHTML) : toNodeOrHTML;
    const getNodeKey = options.getNodeKey ?? defaultGetNodeKey;
    const {activeEl, key: activeElKey} = captureActiveElementKey(fromNode, getNodeKey);
    const effectiveOptions = buildEffectiveOptions(fromNode, options);

    performMorph(fromNode, toNode, effectiveOptions);

    if (activeElKey !== null && doc?.activeElement !== activeEl) {
        findAndFocusNodeByKey(fromNode, activeElKey, getNodeKey);
    }
}

/**
 * Walks a container tree to find and focus the element matching the given key.
 *
 * @param container - The container to search within.
 * @param key - The node key to match.
 * @param getNodeKey - Key extractor function.
 */
function findAndFocusNodeByKey(container: HTMLElement, key: NodeKey, getNodeKey: (node: Node) => NodeKey) {
    if (getNodeKey(container) === key) {
        container.focus();
        return;
    }
    const walker = doc?.createTreeWalker(container, Node.ELEMENT_NODE, {acceptNode: () => NodeFilter.FILTER_ACCEPT});
    if (!walker) {
        return;
    }
    while (walker.nextNode()) {
        if (getNodeKey(walker.currentNode) === key) {
            (walker.currentNode as HTMLElement).focus();
            return;
        }
    }
}
