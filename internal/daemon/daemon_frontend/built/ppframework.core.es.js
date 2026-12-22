var __pikoModuleURL = import.meta.url;

const ACTIVE_RUNTIME_PROPERTY = "__pikoRuntime";

const EARLIER_RUNTIME_PROPERTY = "__pikoPageContext";

class RuntimeConflictError extends Error {
  constructor(message) {
    super(message);
    this.name = "RuntimeConflictError";
  }
}

function findActiveRuntime(win) {
  const recorded = Reflect.get(win, ACTIVE_RUNTIME_PROPERTY);
  if (isActiveRuntime(recorded)) {
    return recorded;
  }
  if (isPageContext(Reflect.get(win, EARLIER_RUNTIME_PROPERTY))) {
    return {
      version: null,
      moduleURL: "an earlier runtime"
    };
  }
  return null;
}

function isActiveRuntime(value) {
  if (typeof value !== "object" || value === null) {
    return false;
  }
  const version = Reflect.get(value, "version");
  const moduleURL = Reflect.get(value, "moduleURL");
  return typeof moduleURL === "string" && (version === null || typeof version === "string");
}

function isPageContext(value) {
  return typeof value === "object" && value !== null && typeof Reflect.get(value, "loadModule") === "function";
}

function describeRuntime(runtime) {
  return runtime.version ? `version ${runtime.version} from ${runtime.moduleURL}` : runtime.moduleURL;
}

function claimRuntime(deps, own) {
  const existing = findActiveRuntime(deps.win);
  if (!existing) {
    Reflect.defineProperty(deps.win, ACTIVE_RUNTIME_PROPERTY, {
      value: Object.freeze({
        ...own
      }),
      configurable: true,
      enumerable: false,
      writable: false
    });
    return;
  }
  const reloading = deps.claimReload();
  if (reloading) {
    deps.reload();
  }
  throw new RuntimeConflictError(`[piko] A runtime (${describeRuntime(existing)}) already runs in this page, so this copy (${describeRuntime(own)}) will not start. ${reloading ? "Reloading the page." : "Reload the page to update it."}`);
}

const RUNTIME_VERSION_HEADER = "X-PP-Runtime";

const RUNTIME_VERSION_PATTERN = /^[0-9a-f]{16}$/;

const RELOAD_STORAGE_KEY = "piko:runtime-reload-at";

const RELOAD_INTERVAL_MS = 6e4;

const VERSION_SEGMENT_FROM_END = 2;

function isRuntimeVersion(value) {
  return typeof value === "string" && RUNTIME_VERSION_PATTERN.test(value);
}

function runtimeVersionFromModuleURL(moduleURL) {
  let pathname;
  try {
    pathname = new URL(moduleURL).pathname;
  } catch {
    return null;
  }
  const segments = pathname.split("/");
  if (segments.length < VERSION_SEGMENT_FROM_END || segments[segments.length - 1] === "") {
    return null;
  }
  const candidate = segments[segments.length - VERSION_SEGMENT_FROM_END];
  return isRuntimeVersion(candidate) ? candidate : null;
}

function isWithinReloadInterval(lastReloadAt, now) {
  if (!Number.isFinite(lastReloadAt) || lastReloadAt <= 0) {
    return false;
  }
  const elapsed = now - lastReloadAt;
  return elapsed >= 0 && elapsed < RELOAD_INTERVAL_MS;
}

function claimReloadSlot(reloadStore, now) {
  if (!reloadStore) {
    return false;
  }
  try {
    if (isWithinReloadInterval(Number(reloadStore.getItem(RELOAD_STORAGE_KEY)), now)) {
      return false;
    }
    reloadStore.setItem(RELOAD_STORAGE_KEY, String(now));
    return true;
  } catch {
    return false;
  }
}

function createRuntimeVersionGate(options) {
  const ownVersion = isRuntimeVersion(options.ownVersion) ? options.ownVersion : null;
  const reloadStore = options.reloadStore ?? null;
  const now = options.now ?? Date.now;
  let stale = false;
  return {
    ownVersion: ownVersion,
    observe(headers) {
      const serverVersion = headers?.get(RUNTIME_VERSION_HEADER);
      if (ownVersion === null || !isRuntimeVersion(serverVersion) || serverVersion === ownVersion) {
        return false;
      }
      stale = true;
      return true;
    },
    isStale() {
      return stale;
    },
    claimReload() {
      return claimReloadSlot(reloadStore, now());
    }
  };
}

function browserReloadStore() {
  try {
    return typeof sessionStorage === "undefined" ? null : sessionStorage;
  } catch {
    return null;
  }
}

const runtimeVersionGate = createRuntimeVersionGate({
  ownVersion: runtimeVersionFromModuleURL(__pikoModuleURL),
  reloadStore: browserReloadStore()
});

if (typeof window !== "undefined") {
  claimRuntime({
    win: window,
    reload: () => window.location.reload(),
    claimReload: () => runtimeVersionGate.claimReload()
  }, {
    version: runtimeVersionGate.ownVersion,
    moduleURL: __pikoModuleURL
  });
}

const TOKEN_CONTROLLED_SELECTOR = 'script, style, link[rel~="modulepreload"]';

const capturedPageTokens = /* @__PURE__ */ new WeakMap;

function readTokenFromScripts(doc2) {
  const script = doc2.querySelector("script[nonce]");
  if (!script) {
    return "";
  }
  const token = script.nonce ?? "";
  if (token !== "") {
    return token;
  }
  return script.getAttribute("nonce") ?? "";
}

function capturePageCSPToken(doc2 = document) {
  capturedPageTokens.set(doc2, readTokenFromScripts(doc2));
}

function readPageCSPToken(doc2 = document) {
  return capturedPageTokens.get(doc2) ?? readTokenFromScripts(doc2);
}

function setToken(element, token) {
  element.removeAttribute("nonce");
  element.nonce = token;
}

function applyPageCSPToken(element, doc2 = document) {
  setToken(element, readPageCSPToken(doc2));
  return element;
}

function applyPageCSPTokenToTree(root, doc2 = document) {
  if (root.nodeType !== Node.ELEMENT_NODE && root.nodeType !== Node.DOCUMENT_FRAGMENT_NODE) {
    return;
  }
  const token = readPageCSPToken(doc2);
  if (root.nodeType === Node.ELEMENT_NODE && root.matches(TOKEN_CONTROLLED_SELECTOR)) {
    setToken(root, token);
  }
  for (const element of root.querySelectorAll(TOKEN_CONTROLLED_SELECTOR)) {
    setToken(element, token);
  }
}

function parseWithPageCSPToken(html, doc2 = document) {
  const template = doc2.createElement("template");
  template.innerHTML = html;
  const fragment = doc2.importNode(template.content, true);
  applyPageCSPTokenToTree(fragment, doc2);
  return fragment;
}

function cloneWithPageCSPToken(nodes, doc2 = document) {
  const fragment = doc2.createDocumentFragment();
  for (const node of nodes) {
    fragment.appendChild(doc2.importNode(node, true));
  }
  applyPageCSPTokenToTree(fragment, doc2);
  return fragment;
}

const CSP_TOKEN_ATTRIBUTE = "nonce";

const ELEMENT_NODE = 1;

const TEXT_NODE = 3;

const COMMENT_NODE = 8;

const DOCUMENT_FRAGMENT_NODE = 11;

const doc = typeof document === "undefined" ? void 0 : document;

const parentsWithReportedDuplicateKeys = /* @__PURE__ */ new WeakSet;

function upgradeCustomElements(node) {
  if (typeof customElements === "undefined" || typeof customElements.upgrade !== "function") {
    return;
  }
  if (node.nodeType !== ELEMENT_NODE && node.nodeType !== DOCUMENT_FRAGMENT_NODE) {
    return;
  }
  customElements.upgrade(node);
}

function syncBooleanAttrProp(fromEl, toEl, name) {
  const fromValue = fromEl[name];
  const toValue = toEl[name];
  if (fromValue !== toValue) {
    fromEl[name] = toValue;
    if (toValue) {
      fromEl.setAttribute(name, "");
    } else {
      fromEl.removeAttribute(name);
    }
  }
}

function handleInput(fromEl, toEl) {
  const from = fromEl;
  const to = toEl;
  syncBooleanAttrProp(from, to, "checked");
  syncBooleanAttrProp(from, to, "disabled");
  if (from !== doc?.activeElement && from.value !== to.value) {
    from.value = to.value;
  }
  if (from.type !== "file" && !to.hasAttribute("value")) {
    from.removeAttribute("value");
  }
}

function handleTextarea(fromEl, toEl) {
  const from = fromEl;
  const to = toEl;
  if (from.value !== to.value) {
    from.value = to.value;
  }
}

function handleOption(fromEl, toEl) {
  syncBooleanAttrProp(fromEl, toEl, "selected");
}

function handleSelect(fromEl, toEl) {
  const from = fromEl;
  const to = toEl;
  if (from.multiple !== to.multiple) {
    from.multiple = to.multiple;
  }
  if (!from.multiple) {
    const selectedValue = Array.from(to.options).find(o => o.selected)?.value;
    if (from.value !== selectedValue) {
      from.value = selectedValue ?? "";
    }
  } else {
    const selectedValues = new Set(Array.from(to.options).filter(o => o.selected).map(o => o.value));
    Array.from(from.options).forEach(o => {
      o.selected = selectedValues.has(o.value);
    });
  }
}

function handleDetails(fromEl, toEl) {
  const from = fromEl;
  const to = toEl;
  if (from.open !== to.open) {
    from.open = to.open;
  }
}

function handleMedia(fromEl, toEl) {
  const from = fromEl;
  const to = toEl;
  if (from.src !== to.src) {
    from.src = to.src;
  }
  if (to.hasAttribute("paused") && !from.paused) {
    from.pause();
  } else if (!to.hasAttribute("paused") && from.paused) {
    if (to.hasAttribute("autoplay")) {
      from.play().catch(err => {
        console.warn("[fragmentMorpher] Media play failed:", err);
      });
    }
  }
  if (from.muted !== to.hasAttribute("muted")) {
    from.muted = to.hasAttribute("muted");
  }
  if (from.loop !== to.hasAttribute("loop")) {
    from.loop = to.hasAttribute("loop");
  }
  const toVolume = to.getAttribute("volume");
  if (toVolume !== null && from.volume !== parseFloat(toVolume)) {
    from.volume = parseFloat(toVolume);
  }
}

const nativeSpecialElHandlers = {
  INPUT: handleInput,
  TEXTAREA: handleTextarea,
  OPTION: handleOption,
  SELECT: handleSelect,
  DETAILS: handleDetails,
  AUDIO: handleMedia,
  VIDEO: handleMedia
};

function isFormAssociated(el) {
  return el.constructor.formAssociated ?? false;
}

function syncCustomElementState(fromEl, toEl) {
  const fromElWithState = fromEl;
  const toElWithState = toEl;
  if ("value" in toElWithState && fromElWithState.value !== toElWithState.value) {
    fromElWithState.value = toElWithState.value;
  }
  if ("checked" in toElWithState && fromElWithState.checked !== toElWithState.checked) {
    fromElWithState.checked = toElWithState.checked;
  }
  if (typeof fromElWithState._updateFormState === "function") {
    fromElWithState._updateFormState();
  }
}

function toElement(html) {
  if (!doc) {
    throw new Error("PartialMorpher requires a document environment.");
  }
  const template = doc.createElement("template");
  template.innerHTML = html.trim();
  const firstChild = template.content.firstChild;
  if (template.content.childNodes.length === 1 && firstChild) {
    return firstChild;
  }
  return template.content;
}

function compareNodeNames(fromEl, toEl) {
  return fromEl.nodeName === toEl.nodeName;
}

function defaultGetNodeKey(node) {
  if (node.nodeType === ELEMENT_NODE) {
    const id = node.id;
    return id || null;
  }
  return null;
}

function extractParentScopes(partialAttr) {
  return partialAttr.trim().split(/\s+/).slice(1);
}

function mergePartialScopes(selfScope, parentScopes) {
  if (parentScopes.length === 0) {
    return selfScope;
  }
  return [ selfScope, ...parentScopes ].join(" ");
}

function applyParentScopesToTree(node, parentScopes) {
  if (parentScopes.length === 0) {
    return;
  }
  if (node.nodeType === ELEMENT_NODE) {
    const el = node;
    const currentPartial = el.getAttribute("partial");
    if (currentPartial) {
      const selfScope = currentPartial.trim().split(/\s+/)[0];
      if (selfScope) {
        el.setAttribute("partial", mergePartialScopes(selfScope, parentScopes));
      }
    }
  }
  for (const child of Array.from(node.childNodes)) {
    applyParentScopesToTree(child, parentScopes);
  }
}

function extractParentScopesFromChildren(container) {
  const childWithPartial = container.querySelector("[partial]:not([slot])");
  const partialAttr = childWithPartial?.getAttribute("partial");
  if (partialAttr) {
    return extractParentScopes(partialAttr);
  }
  if (container.hasAttribute("partial_name") || container.hasAttribute("partial_src")) {
    const containerPartial = container.getAttribute("partial");
    if (containerPartial) {
      return extractParentScopes(containerPartial);
    }
  }
  return [];
}

function splitScopes(partialAttr) {
  return partialAttr.trim().split(/\s+/);
}

function containsAllScopes(scopes, requiredScopes) {
  return requiredScopes.every(scope => scopes.includes(scope));
}

function isRenderedByOtherScope(from, to) {
  if (from.nodeType !== ELEMENT_NODE || to.nodeType !== ELEMENT_NODE) {
    return false;
  }
  const fromPartial = from.getAttribute("partial")?.trim();
  const toPartial = to.getAttribute("partial")?.trim();
  if (!fromPartial || !toPartial || fromPartial === toPartial) {
    return false;
  }
  const fromScopes = splitScopes(fromPartial);
  const toScopes = splitScopes(toPartial);
  return !containsAllScopes(fromScopes, toScopes) && !containsAllScopes(toScopes, fromScopes);
}

function isSelfAddedByComponent(element, attributeName) {
  const host = element;
  return typeof host.hasSelfAddedAttribute === "function" && host.hasSelfAddedAttribute(attributeName);
}

const PRESERVE_ATTR_NAME = "pk-no-refresh-attrs";

function buildPreservedAttrsList(fromEl) {
  const preserved = fromEl.getAttribute(PRESERVE_ATTR_NAME)?.split(",").map(s => s.trim()) ?? [];
  if (fromEl.hasAttribute(PRESERVE_ATTR_NAME)) {
    preserved.push(PRESERVE_ATTR_NAME);
  }
  return preserved;
}

function handlePartialScopePreservation(fromEl, toEl, options) {
  if (!options?.preservePartialScopes) {
    return false;
  }
  const existingPartial = fromEl.getAttribute("partial");
  const newPartial = toEl.getAttribute("partial");
  if (!existingPartial || !newPartial) {
    return false;
  }
  const parentScopes = extractParentScopes(existingPartial);
  const selfScope = newPartial.trim().split(/\s+/)[0];
  if (!selfScope) {
    return false;
  }
  fromEl.setAttribute("partial", mergePartialScopes(selfScope, parentScopes));
  return true;
}

function shouldSkipAttrUpdate(attrName, ctx) {
  if (attrName === CSP_TOKEN_ATTRIBUTE) {
    return true;
  }
  if (attrName === "pk-ev-bound" || attrName === "pk-sync-bound") {
    return true;
  }
  if (ctx.partialScopeHandled && attrName === "partial") {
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

function syncToAttrs(fromEl, toEl, ctx) {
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

function keepsLiveAttr(fromEl, attrName, ctx) {
  if (attrName === CSP_TOKEN_ATTRIBUTE) {
    return true;
  }
  if (attrName === "pk-ev-bound" || attrName === "pk-sync-bound") {
    return true;
  }
  if (ctx.partialScopeHandled && attrName === "partial") {
    return true;
  }
  if (ctx.preservedAttrs.includes(attrName)) {
    return true;
  }
  return isSelfAddedByComponent(fromEl, attrName);
}

function removeStaleAttrs(fromEl, toEl, ctx) {
  for (const fromAttr of Array.from(fromEl.attributes)) {
    if (keepsLiveAttr(fromEl, fromAttr.name, ctx)) {
      continue;
    }
    if (!toEl.hasAttributeNS(fromAttr.namespaceURI, fromAttr.localName)) {
      fromEl.removeAttributeNS(fromAttr.namespaceURI, fromAttr.localName);
    }
  }
}

function morphAttrs(fromEl, toEl, options) {
  const ownedAttrs = options?.ownedAttributes;
  const ctx = {
    preservedAttrs: buildPreservedAttrsList(fromEl),
    ownedAttrs: ownedAttrs,
    isOwnedMode: Boolean(ownedAttrs && ownedAttrs.length > 0),
    partialScopeHandled: handlePartialScopePreservation(fromEl, toEl, options)
  };
  syncToAttrs(fromEl, toEl, ctx);
  if (!ctx.isOwnedMode) {
    removeStaleAttrs(fromEl, toEl, ctx);
  }
}

function isSignificantNode(node) {
  return node.nodeType === ELEMENT_NODE || node.nodeType === TEXT_NODE || node.nodeType === COMMENT_NODE;
}

function warnDuplicateKey(parent, key) {
  if (parentsWithReportedDuplicateKeys.has(parent)) {
    return;
  }
  parentsWithReportedDuplicateKeys.add(parent);
  console.warn(`[fragmentMorpher] duplicate key "${key}" among sibling nodes. Morphing will pair them by document order, but keys should be unique - check the p-key expression for this list.`, parent);
}

function buildFromNodeMaps(fromEl, getNodeKey2) {
  const fromNodesByKey = /* @__PURE__ */ new Map;
  const unkeyedFromNodes = [];
  for (const child of Array.from(fromEl.childNodes)) {
    if (!isSignificantNode(child)) {
      continue;
    }
    const key = getNodeKey2(child);
    if (key === null) {
      unkeyedFromNodes.push(child);
      continue;
    }
    const existing = fromNodesByKey.get(key);
    if (existing) {
      existing.push(child);
      warnDuplicateKey(fromEl, key);
    } else {
      fromNodesByKey.set(key, [ child ]);
    }
  }
  return {
    fromNodesByKey: fromNodesByKey,
    unkeyedFromNodes: unkeyedFromNodes
  };
}

function discardUnmatchedNodes(fromNodesByKey, unkeyedFromNodes, unkeyedFromIndex, skippedUnkeyed, options) {
  const discard = nodeToDiscard => {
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

function findFromMatch(toChild, cursor, state, getNodeKey2) {
  const toKey = getNodeKey2(toChild);
  if (toKey !== null) {
    const matches = state.fromNodesByKey.get(toKey);
    if (matches && matches.length > 0) {
      const match = matches.shift();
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
  return toChild.nodeType === ELEMENT_NODE ? takeUnclaimedKeyedCursor(toChild, cursor, state, getNodeKey2) : null;
}

function hasSurplusUnkeyedFromNodes(state, cursor, neededCount) {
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

function takeUnkeyedCursor(toChild, cursor, state) {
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

function takeUnclaimedKeyedCursor(toChild, cursor, state, getNodeKey2) {
  if (cursor === null || !compareNodeNames(toChild, cursor) || !sharesPartial(toChild, cursor)) {
    return null;
  }
  const cursorKey = getNodeKey2(cursor);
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

function sharesPartial(first, second) {
  return first.getAttribute("partial_name") === second.getAttribute("partial_name");
}

function nextElement(node) {
  let current = node;
  while (current && current.nodeType !== ELEMENT_NODE) {
    current = current.nextSibling;
  }
  return current;
}

function collectToChildInfo(toEl, getNodeKey2) {
  const toKeys = /* @__PURE__ */ new Set;
  const remainingUnkeyedToByName = /* @__PURE__ */ new Map;
  for (const child of Array.from(toEl.childNodes)) {
    if (!isSignificantNode(child)) {
      continue;
    }
    const key = getNodeKey2(child);
    if (key !== null) {
      toKeys.add(key);
    } else if (child.nodeType === ELEMENT_NODE) {
      const name = child.nodeName.toUpperCase();
      remainingUnkeyedToByName.set(name, (remainingUnkeyedToByName.get(name) ?? 0) + 1);
    }
  }
  return {
    toKeys: toKeys,
    remainingUnkeyedToByName: remainingUnkeyedToByName
  };
}

function morphChildren(fromEl, toEl, isParentPreserved, options) {
  const getNodeKey2 = options.getNodeKey ?? defaultGetNodeKey;
  const {fromNodesByKey: fromNodesByKey, unkeyedFromNodes: unkeyedFromNodes} = buildFromNodeMaps(fromEl, getNodeKey2);
  const {toKeys: toKeys, remainingUnkeyedToByName: remainingUnkeyedToByName} = collectToChildInfo(toEl, getNodeKey2);
  const state = {
    fromNodesByKey: fromNodesByKey,
    unkeyedFromNodes: unkeyedFromNodes,
    unkeyedFromIndex: 0,
    skippedUnkeyed: [],
    toKeys: toKeys,
    remainingUnkeyedToByName: remainingUnkeyedToByName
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
    const fromMatch = findFromMatch(toChild, nextElement(fromChild), state, getNodeKey2);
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

function morphElementNode(fromEl, toEl, isParentPreserved, currentOptions) {
  let preserveEl;
  if (fromEl.hasAttribute("pk-refresh")) {
    preserveEl = false;
  } else if (fromEl.hasAttribute("pk-no-refresh")) {
    preserveEl = true;
  } else {
    preserveEl = isParentPreserved;
  }
  if (!preserveEl) {
    if (currentOptions.onBeforeElUpdated?.(fromEl, toEl) !== false) {
      morphAttrs(fromEl, toEl, currentOptions);
    }
    const nativeHandler = nativeSpecialElHandlers[fromEl.nodeName.toUpperCase()];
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

function replaceIncompatibleNode(from, to, currentOptions) {
  const replacement = addTargetNode(to, currentOptions, newNode => {
    from.parentNode?.replaceChild(newNode, from);
    currentOptions.onNodeDiscarded?.(from);
  });
  return replacement ?? from;
}

function addTargetNode(to, options, insert) {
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

function morphNode(from, to, isParentPreserved, currentOptions) {
  if (currentOptions.onBeforeNodeDiscarded?.(from) === false) {
    return from;
  }
  if (from.nodeType === ELEMENT_NODE && to.nodeType === DOCUMENT_FRAGMENT_NODE) {
    morphChildren(from, to, isParentPreserved, currentOptions);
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
  return morphElementNode(from, to, isParentPreserved, currentOptions);
}

function mustReplaceMatch(from, to, currentOptions) {
  if (currentOptions.preservePartialScopes) {
    return false;
  }
  return isRenderedByOtherScope(from, to);
}

function morphMatchedChild(from, to, isParentPreserved, currentOptions) {
  if (!mustReplaceMatch(from, to, currentOptions)) {
    return morphNode(from, to, isParentPreserved, currentOptions);
  }
  if (currentOptions.onBeforeNodeDiscarded?.(from) === false) {
    return from;
  }
  return replaceIncompatibleNode(from, to, currentOptions);
}

function captureActiveElementKey(fromNode, getNodeKey2) {
  const activeEl = doc?.activeElement;
  const key = activeEl && fromNode.contains(activeEl) ? getNodeKey2(activeEl) : null;
  return {
    activeEl: activeEl,
    key: key
  };
}

function buildEffectiveOptions(fromNode, options) {
  if (!options.preservePartialScopes || options._parentScopesToInherit) {
    return options;
  }
  const parentScopes = extractParentScopesFromChildren(fromNode);
  if (parentScopes.length === 0) {
    return options;
  }
  return {
    ...options,
    _parentScopesToInherit: parentScopes
  };
}

function performMorph(fromNode, toNode, options) {
  const initialPreserve = options.initialState === "pk-no-refresh";
  if (options.childrenOnly) {
    const containerPreserved = fromNode.hasAttribute("pk-no-refresh") || initialPreserve && !fromNode.hasAttribute("pk-refresh");
    morphChildren(fromNode, toNode, containerPreserved, options);
  } else {
    morphNode(fromNode, toNode, initialPreserve, options);
  }
}

function fragmentMorpher(fromNode, toNodeOrHTML, options = {}) {
  if (!fromNode || !toNodeOrHTML) {
    return;
  }
  const toNode = typeof toNodeOrHTML === "string" ? toElement(toNodeOrHTML) : toNodeOrHTML;
  const getNodeKey2 = options.getNodeKey ?? defaultGetNodeKey;
  const {activeEl: activeEl, key: activeElKey} = captureActiveElementKey(fromNode, getNodeKey2);
  const effectiveOptions = buildEffectiveOptions(fromNode, options);
  performMorph(fromNode, toNode, effectiveOptions);
  if (activeElKey !== null && doc?.activeElement !== activeEl) {
    findAndFocusNodeByKey(fromNode, activeElKey, getNodeKey2);
  }
}

function findAndFocusNodeByKey(container, key, getNodeKey2) {
  if (getNodeKey2(container) === key) {
    container.focus();
    return;
  }
  const walker = doc?.createTreeWalker(container, Node.ELEMENT_NODE, {
    acceptNode: () => NodeFilter.FILTER_ACCEPT
  });
  if (!walker) {
    return;
  }
  while (walker.nextNode()) {
    if (getNodeKey2(walker.currentNode) === key) {
      walker.currentNode.focus();
      return;
    }
  }
}

let _onDOMUpdated = null;

function registerDOMUpdater(callback) {
  _onDOMUpdated = callback;
}

function notifyDOMUpdated(root) {
  if (_onDOMUpdated) {
    _onDOMUpdated(root);
  }
}

const LOADING_CLASS = "pk-loading";

const ARIA_BUSY_ATTR$1 = "aria-busy";

function applyLoadingIndicator(el) {
  el.classList.add(LOADING_CLASS);
  el.setAttribute(ARIA_BUSY_ATTR$1, "true");
}

function removeLoadingIndicator(el) {
  el.classList.remove(LOADING_CLASS);
  el.removeAttribute(ARIA_BUSY_ATTR$1);
}

function getNodeKey(node) {
  if (node.nodeType !== Node.ELEMENT_NODE) {
    return null;
  }
  const el = node;
  const baseKey = el.dataset.stableId ?? el.getAttribute("p-key") ?? (el.id || null);
  if (baseKey === null) {
    return null;
  }
  const partialName = el.getAttribute("partial_name");
  return partialName ? `${partialName}@${baseKey}` : baseKey;
}

function transformRelativeKeys(sourceEl, targetEl) {
  const targetKey = targetEl.getAttribute("p-key");
  const sourceKey = sourceEl.getAttribute("p-key");
  if (!targetKey || !sourceKey) {
    return;
  }
  const elementsWithKeys = [ sourceEl, ...Array.from(sourceEl.querySelectorAll("[p-key]")) ];
  for (const el of elementsWithKeys) {
    const currentKey = el.getAttribute("p-key");
    if (!currentKey) {
      continue;
    }
    if (currentKey === sourceKey) {
      el.setAttribute("p-key", targetKey);
    } else if (currentKey.startsWith(`${sourceKey}:`)) {
      const suffix = currentKey.slice(sourceKey.length);
      el.setAttribute("p-key", targetKey + suffix);
    }
  }
}

const LIFECYCLE_HOOK_NAMES = [ "onConnected", "onDisconnected", "onBeforeRender", "onAfterRender", "onUpdated" ];

const LEGACY_REGISTRATION_ORDER = [ "onDisconnected", "onBeforeRender", "onAfterRender", "onUpdated", "onConnected" ];

const ELEMENT_CLEANUP_LABEL = "element cleanup";

const LIFECYCLE_CLEANUP_LABEL = "lifecycle cleanup";

const PAGE_LIFECYCLE_WARNING_THRESHOLD = 100;

const pageCleanups = [];

const elementCleanups = /* @__PURE__ */ new WeakMap;

const elementsCleaningUp = /* @__PURE__ */ new WeakSet;

const partialLifecycleState = /* @__PURE__ */ new WeakMap;

const pageLifecycleEntries = [];

let currentPageVisit = {};

let endingPageVisit = false;

let warnedAboutPageLifecycles = false;

const MAX_SCOPE_TABLE_ENTRIES = 1024;

const MAX_RETAINED_SCOPE_TABLE_ENTRIES = 256;

const scopeTable = /* @__PURE__ */ new Map;

function trimScopeTable(limit) {
  while (scopeTable.size > limit) {
    const oldestKey = scopeTable.keys().next().value;
    if (oldestKey === void 0) {
      break;
    }
    scopeTable.delete(oldestKey);
  }
}

function invokeEach(callbacks, label, ...args) {
  for (const callback of [ ...callbacks ]) {
    try {
      callback(...args);
    } catch (error) {
      console.error(`[pk] Error in ${label}:`, error);
    }
  }
}

function newLifecycleState() {
  return {
    callbacks: {
      onConnected: [],
      onDisconnected: [],
      onBeforeRender: [],
      onAfterRender: [],
      onUpdated: []
    },
    connectedOnce: false,
    disconnecting: false,
    cleanups: [],
    ended: false
  };
}

function getOrCreateState(scope) {
  let state = partialLifecycleState.get(scope);
  if (!state) {
    state = newLifecycleState();
    partialLifecycleState.set(scope, state);
  }
  return state;
}

function runConnected(state) {
  if (state.disconnecting || state.connectedOnce) {
    return;
  }
  state.connectedOnce = true;
  invokeEach(state.callbacks.onConnected, "onConnected");
}

function runDisconnected(state) {
  if (state.disconnecting) {
    return;
  }
  state.disconnecting = true;
  try {
    invokeEach(state.callbacks.onDisconnected, "onDisconnected");
    invokeEach(state.cleanups.splice(0), LIFECYCLE_CLEANUP_LABEL);
  } finally {
    state.disconnecting = false;
    state.connectedOnce = false;
  }
}

function connectAddedCallback(state, callback) {
  if (state.disconnecting) {
    return;
  }
  if (state.connectedOnce) {
    invokeEach([ callback ], "onConnected");
    return;
  }
  runConnected(state);
}

function addPartialCallback(state, scope, hookName, callback) {
  state.callbacks[hookName].push(callback);
  if (hookName === "onConnected" && scope.isConnected) {
    connectAddedCallback(state, callback);
  }
}

function addPageCallback(state, hookName, callback) {
  if (state.ended) {
    return;
  }
  state.callbacks[hookName].push(callback);
  if (hookName === "onConnected") {
    connectAddedCallback(state, callback);
  }
}

function addCleanup(state, cleanupFunction) {
  if (state.ended) {
    invokeEach([ cleanupFunction ], LIFECYCLE_CLEANUP_LABEL);
    return;
  }
  state.cleanups.push(cleanupFunction);
}

function statesRenderedWith(renderedElement) {
  const states = pageLifecycleEntries.filter(entry => entry.scope.contains(renderedElement)).map(entry => entry.state);
  const partialState = partialLifecycleState.get(renderedElement);
  return partialState ? [ partialState, ...states ] : states;
}

function createPageLifecycleState(scope, visit) {
  const state = newLifecycleState();
  if (endingPageVisit || visit !== void 0 && visit !== currentPageVisit) {
    state.ended = true;
    return state;
  }
  warnIfScopeDetached(scope);
  pageLifecycleEntries.push({
    scope: scope,
    state: state
  });
  warnIfManyPageLifecycles();
  return state;
}

function warnIfScopeDetached(scope) {
  if (scope.isConnected) {
    return;
  }
  console.warn("[pk] A page script is scoped to an element that is not in the DOM:", scope);
}

function warnIfManyPageLifecycles() {
  if (warnedAboutPageLifecycles || pageLifecycleEntries.length <= PAGE_LIFECYCLE_WARNING_THRESHOLD) {
    return;
  }
  warnedAboutPageLifecycles = true;
  console.warn("[pk] The page holds many page script lifecycles. A script may be creating page contexts in a loop:", pageLifecycleEntries.length);
}

function _currentPageVisit() {
  return currentPageVisit;
}

function _createPageLifecycle(scope, visit) {
  const state = createPageLifecycleState(scope, visit);
  return {
    add: (hookName, callback) => {
      addPageCallback(state, hookName, callback);
    },
    addCleanup: cleanupFunction => {
      addCleanup(state, cleanupFunction);
    }
  };
}

function _endPageVisit() {
  const ending = pageLifecycleEntries.splice(0);
  for (const entry of ending) {
    entry.state.ended = true;
  }
  const wasEnding = endingPageVisit;
  endingPageVisit = true;
  try {
    for (const entry of ending) {
      runDisconnected(entry.state);
    }
  } finally {
    endingPageVisit = wasEnding;
    currentPageVisit = {};
    warnedAboutPageLifecycles = false;
    trimScopeTable(MAX_RETAINED_SCOPE_TABLE_ENTRIES);
  }
}

function _registerLifecycle(scope, callbacks) {
  const state = getOrCreateState(scope);
  for (const hookName of LEGACY_REGISTRATION_ORDER) {
    const callback = callbacks[hookName];
    if (callback) {
      addPartialCallback(state, scope, hookName, callback);
    }
  }
}

function _addLifecycleCallback(scope, hookName, callback) {
  addPartialCallback(getOrCreateState(scope), scope, hookName, callback);
}

function _executeConnected(scope) {
  const state = partialLifecycleState.get(scope);
  if (state) {
    runConnected(state);
  }
}

function _executeDisconnected(scope) {
  const state = partialLifecycleState.get(scope);
  if (state) {
    runDisconnected(state);
  }
}

function _executeBeforeRender(scope) {
  for (const state of statesRenderedWith(scope)) {
    invokeEach(state.callbacks.onBeforeRender, "onBeforeRender");
  }
}

function _executeAfterRender(scope) {
  for (const state of statesRenderedWith(scope)) {
    invokeEach(state.callbacks.onAfterRender, "onAfterRender");
  }
}

function _executeUpdated(scope, context) {
  for (const state of statesRenderedWith(scope)) {
    invokeEach(state.callbacks.onUpdated, "onUpdated", context);
  }
}

function _executeConnectedForPartials(container) {
  const partials = container.querySelectorAll("[partial]");
  for (const partial2 of partials) {
    _executeConnected(partial2);
  }
}

function onCleanup(cleanupFunction, scope) {
  if (scope && elementsCleaningUp.has(scope)) {
    invokeEach([ cleanupFunction ], ELEMENT_CLEANUP_LABEL);
    return;
  }
  if (scope) {
    let scopeCleanups = elementCleanups.get(scope);
    if (!scopeCleanups) {
      scopeCleanups = [];
      elementCleanups.set(scope, scopeCleanups);
    }
    scopeCleanups.push(cleanupFunction);
  } else {
    pageCleanups.push(cleanupFunction);
  }
}

function _runPageCleanup() {
  invokeEach(pageCleanups.splice(0), "page cleanup");
}

let cleanupObserver = null;

function _initCleanupObserver() {
  if (cleanupObserver) {
    return;
  }
  cleanupObserver = new MutationObserver(mutations => {
    for (const mutation of mutations) {
      for (const node of mutation.removedNodes) {
        if (typeof Element !== "undefined" && node instanceof Element) {
          runElementCleanups(node);
        }
      }
    }
  });
  cleanupObserver.observe(document.body, {
    childList: true,
    subtree: true
  });
}

function runCleanupsOf(element) {
  const cleanups = elementCleanups.get(element);
  if (!cleanups) {
    return;
  }
  elementCleanups.delete(element);
  elementsCleaningUp.add(element);
  try {
    invokeEach(cleanups, ELEMENT_CLEANUP_LABEL);
  } finally {
    elementsCleaningUp.delete(element);
  }
}

function runElementCleanups(element) {
  executeDisconnectedForRemovedPartials(element);
  runCleanupsOf(element);
  for (const child of element.querySelectorAll("*")) {
    runCleanupsOf(child);
  }
}

function executeDisconnectedForRemovedPartials(element) {
  if (element.hasAttribute("partial")) {
    _executeDisconnected(element);
  }
  const partials = element.querySelectorAll("[partial]");
  for (const partial2 of partials) {
    _executeDisconnected(partial2);
  }
}

function getCallbackNames(callbacks) {
  return LIFECYCLE_HOOK_NAMES.filter(hookName => callbacks[hookName].length > 0);
}

function isPartialConnected(element) {
  return partialLifecycleState.get(element)?.connectedOnce ?? false;
}

function createDebugAPI() {
  return {
    getPartialInfo(element) {
      const state = partialLifecycleState.get(element);
      const cleanups = elementCleanups.get(element);
      return {
        exists: state !== void 0,
        partialName: element.getAttribute("partial_name") ?? element.getAttribute("data-partial-name"),
        partialId: element.getAttribute("partial") ?? element.getAttribute("data-partial"),
        isConnected: isPartialConnected(element),
        connectedOnce: state?.connectedOnce ?? false,
        registeredCallbacks: state ? getCallbackNames(state.callbacks) : [],
        cleanupCount: (state?.cleanups.length ?? 0) + (cleanups?.length ?? 0)
      };
    },
    isConnected(element) {
      return isPartialConnected(element);
    },
    getCleanupCount(element) {
      const state = partialLifecycleState.get(element);
      const cleanups = elementCleanups.get(element);
      return (state?.cleanups.length ?? 0) + (cleanups?.length ?? 0);
    },
    getRegisteredCallbacks(element) {
      const state = partialLifecycleState.get(element);
      return state ? getCallbackNames(state.callbacks) : [];
    },
    getAllConnectedPartials() {
      const partials = document.querySelectorAll("[partial], [data-partial]");
      return Array.from(partials).filter(isPartialConnected);
    },
    getPageScripts() {
      return pageLifecycleEntries.map(({state: state}) => ({
        connectedOnce: state.connectedOnce,
        registeredCallbacks: getCallbackNames(state.callbacks),
        cleanupCount: state.cleanups.length
      }));
    },
    isAvailable() {
      return true;
    },
    resolveScope(token) {
      const registered = scopeTable.get(token);
      if (registered !== void 0) {
        return registered;
      }
      if (typeof window !== "undefined" && window.__pikoScopeTable !== void 0 && Object.prototype.hasOwnProperty.call(window.__pikoScopeTable, token)) {
        return window.__pikoScopeTable[token];
      }
      return void 0;
    },
    registerScopeTable(table) {
      for (const [token, componentName] of Object.entries(table)) {
        if (scopeTable.has(token)) {
          scopeTable.delete(token);
        }
        scopeTable.set(token, componentName);
      }
      trimScopeTable(MAX_SCOPE_TABLE_ENTRIES);
    }
  };
}

if (typeof window !== "undefined") {
  window.__pikoDebug = createDebugAPI();
}

const MAX_DIAGNOSTICS_PER_PAGE_VISIT = 100;

const KEY_SEPARATOR = "\0";

let emitDiagnostic = null;

const heldPayloads = [];

let reportedVisit = null;

const reportedKeys = /* @__PURE__ */ new Set;

function registerDiagnosticEmitter(emitter) {
  emitDiagnostic = emitter;
  const held = heldPayloads.splice(0);
  for (const payload of held) {
    emitter(payload);
  }
}

function claimReport(report) {
  const visit = _currentPageVisit();
  if (visit !== reportedVisit) {
    reportedVisit = visit;
    reportedKeys.clear();
  }
  const key = `${report.kind}${KEY_SEPARATOR}${report.name}`;
  if (reportedKeys.has(key) || reportedKeys.size >= MAX_DIAGNOSTICS_PER_PAGE_VISIT) {
    return false;
  }
  reportedKeys.add(key);
  return true;
}

function reportDiagnostic(report) {
  if (!claimReport(report)) {
    return;
  }
  const payload = {
    kind: report.kind,
    name: report.name,
    context: report.context ?? window.location.pathname,
    source: report.source,
    timestamp: Date.now()
  };
  if (!emitDiagnostic) {
    heldPayloads.push(payload);
    return;
  }
  emitDiagnostic(payload);
}

function debounce(handler, ms) {
  let timeoutId;
  return (...args) => {
    clearTimeout(timeoutId);
    timeoutId = setTimeout(() => handler(...args), ms);
  };
}

function throttle(handler, ms) {
  let lastCall = 0;
  return (...args) => {
    const now = Date.now();
    if (now - lastCall >= ms) {
      lastCall = now;
      handler(...args);
    }
  };
}

const MAX_ASCII_CONTROL_CODE = 31;

const ASCII_DELETE_CODE = 127;

const CSS_HEX_RADIX = 16;

function escapeCSSAttrValue(value) {
  if (typeof CSS !== "undefined" && typeof CSS.escape === "function") {
    return CSS.escape(value);
  }
  let escaped = "";
  for (const char of value) {
    const code = char.codePointAt(0);
    if (code === void 0) {
      continue;
    }
    if (code === 0) {
      escaped += "�";
    } else if (code <= MAX_ASCII_CONTROL_CODE || code === ASCII_DELETE_CODE) {
      escaped += `\\${code.toString(CSS_HEX_RADIX)} `;
    } else if (char === "\\" || char === '"' || char === "[" || char === "]") {
      escaped += `\\${char}`;
    } else {
      escaped += char;
    }
  }
  return escaped;
}

const NEVER_SYNC_ATTRS = /* @__PURE__ */ new Set([ "pk-ev-bound", "pk-sync-bound", "p-key" ]);

const SCOPE_ATTR = "partial";

function parseFragment(html) {
  const parser = new DOMParser;
  const doc2 = parser.parseFromString(html, "text/html");
  const container = doc2.querySelector("#app") ?? doc2.body;
  return container.firstElementChild ?? null;
}

function resolveMode(options) {
  return options.mode ?? "merge";
}

function mergeRootScope(el, sourceEl) {
  const existing = el.getAttribute(SCOPE_ATTR);
  const incoming = sourceEl.getAttribute(SCOPE_ATTR);
  if (!existing || !incoming) {
    return;
  }
  const parentScopes = existing.trim().split(/\s+/).slice(1);
  const selfScope = incoming.trim().split(/\s+/)[0];
  const merged = parentScopes.length === 0 ? selfScope : [ selfScope, ...parentScopes ].join(" ");
  if (el.getAttribute(SCOPE_ATTR) !== merged) {
    el.setAttribute(SCOPE_ATTR, merged);
  }
}

function syncRootAttrsFromSource(el, sourceEl, owned, preserve) {
  const preserveSet = new Set(preserve ?? []);
  const candidateNames = owned ?? Array.from(sourceEl.attributes).map(a => a.name);
  let scopeHandled = false;
  for (const name of candidateNames) {
    if (preserveSet.has(name) || NEVER_SYNC_ATTRS.has(name)) {
      continue;
    }
    if (name === SCOPE_ATTR) {
      mergeRootScope(el, sourceEl);
      scopeHandled = true;
      continue;
    }
    const newValue = sourceEl.getAttribute(name);
    if (newValue === null) {
      if (el.hasAttribute(name)) {
        el.removeAttribute(name);
      }
      continue;
    }
    if (el.getAttribute(name) !== newValue) {
      el.setAttribute(name, newValue);
    }
  }
  if (!scopeHandled && !preserveSet.has(SCOPE_ATTR) && sourceEl.hasAttribute(SCOPE_ATTR)) {
    mergeRootScope(el, sourceEl);
  }
}

function captureAttrs(el, preserve) {
  if (!preserve || preserve.length === 0) {
    return null;
  }
  const snapshot2 = /* @__PURE__ */ new Map;
  for (const name of preserve) {
    snapshot2.set(name, el.getAttribute(name));
  }
  return snapshot2;
}

function restoreAttrs(el, snapshot2) {
  if (!snapshot2) {
    return;
  }
  for (const [name, value] of snapshot2) {
    if (value === null) {
      if (el.hasAttribute(name)) {
        el.removeAttribute(name);
      }
    } else if (el.getAttribute(name) !== value) {
      el.setAttribute(name, value);
    }
  }
}

function applyMorph(el, sourceEl, mode, ownedAttrs, preserveAttrs) {
  const morphOptions = {
    getNodeKey: getNodeKey,
    preservePartialScopes: true
  };
  switch (mode) {
   case "merge":
    syncRootAttrsFromSource(el, sourceEl, ownedAttrs, preserveAttrs);
    fragmentMorpher(el, sourceEl, {
      ...morphOptions,
      childrenOnly: true
    });
    return;

   case "replace":
    {
      const snapshot2 = captureAttrs(el, preserveAttrs);
      fragmentMorpher(el, sourceEl, morphOptions);
      restoreAttrs(el, snapshot2);
      return;
    }

   case "children-only":
    fragmentMorpher(el, sourceEl, {
      ...morphOptions,
      childrenOnly: true
    });
    return;

   case "attrs-only":
    syncRootAttrsFromSource(el, sourceEl, ownedAttrs, preserveAttrs);
    return;

   default:
    assertExhaustive(mode);
  }
}

function assertExhaustive(_) {
  throw new Error(`Unhandled ReloadMode: ${String(_)}`);
}

const inFlightReloads = /* @__PURE__ */ new WeakMap;

function beginReload(el) {
  inFlightReloads.get(el)?.abort(new DOMException("Superseded by a newer reload", "AbortError"));
  const controller = new AbortController;
  inFlightReloads.set(el, controller);
  return controller;
}

function isLatestReload(el, controller) {
  return inFlightReloads.get(el) === controller;
}

function hasInFlightReload(element) {
  return inFlightReloads.has(element);
}

async function performReload(el, name, options) {
  const baseSrc = el.getAttribute("partial_src");
  if (!baseSrc) {
    throw new Error(`Partial "${name}" has no partial_src attribute. Is the partial's template marked as public?`);
  }
  let effectiveData = options.data;
  if (!effectiveData) {
    const partialProps = el.getAttribute("partial_props");
    if (partialProps) {
      effectiveData = Object.fromEntries(new URLSearchParams(partialProps));
    }
  }
  const params = new URLSearchParams(effectiveData);
  params.set("_f", "true");
  const url = `${baseSrc}?${params.toString()}`;
  const mode = resolveMode(options);
  const controller = beginReload(el);
  applyLoadingIndicator(el);
  try {
    const response = await fetch(url, {
      signal: controller.signal
    });
    runtimeVersionGate.observe(response.headers);
    if (!response.ok) {
      throw new Error(`Failed to reload partial: ${response.status}`);
    }
    const html = await response.text();
    if (controller.signal.aborted) {
      return;
    }
    const sourceEl = parseFragment(html);
    if (!sourceEl) {
      console.error(`[pk] partial "${name}" received empty or invalid response`);
      return;
    }
    transformRelativeKeys(sourceEl, el);
    applyMorph(el, sourceEl, mode, options.ownedAttrs, options.preserveAttrs);
    if (effectiveData) {
      el.setAttribute("partial_props", new URLSearchParams(effectiveData).toString());
    }
    notifyDOMUpdated(el);
  } catch (error) {
    if (controller.signal.aborted) {
      return;
    }
    console.error(`[pk] Failed to reload partial "${name}":`, {
      url: url,
      args: options.data,
      mode: mode,
      error: error
    });
    throw error;
  } finally {
    if (isLatestReload(el, controller)) {
      inFlightReloads.delete(el);
      removeLoadingIndicator(el);
    }
  }
}

function reportMissingPartial(name, source) {
  console.warn(`[pk] partial "${name}" not found`);
  reportDiagnostic({
    kind: "partial-not-found",
    name: name,
    source: source
  });
}

function partial(nameOrElement) {
  let el;
  let name;
  if (typeof nameOrElement === "string") {
    name = nameOrElement;
    const escapedName = escapeCSSAttrValue(name);
    el = document.querySelector(`[partial_name="${escapedName}"]`);
  } else {
    el = nameOrElement;
    name = el.getAttribute("partial_name") ?? el.getAttribute("partial") ?? "unknown";
  }
  return {
    element: el,
    async reload(data) {
      if (!el) {
        reportMissingPartial(name, "piko.partial().reload");
        return;
      }
      return performReload(el, name, {
        data: data
      });
    },
    async reloadWithOptions(options) {
      if (!el) {
        reportMissingPartial(name, "piko.partial().reloadWithOptions");
        return;
      }
      return performReload(el, name, options);
    }
  };
}

const listeners = /* @__PURE__ */ new Map;

const REACTIVE_RAW = /* @__PURE__ */ Symbol.for("piko.reactivity.rawTarget");

const bus = {
  emit(event, data) {
    const handlers = listeners.get(event);
    if (handlers) {
      let payload;
      try {
        payload = snapshot(data, /* @__PURE__ */ new WeakMap);
      } catch (error) {
        console.error(`[pk] Error snapshotting payload for "${event}":`, error);
        payload = data;
      }
      handlers.forEach(fn => {
        try {
          fn(payload);
        } catch (error) {
          console.error(`[pk] Error in bus handler for "${event}":`, error);
        }
      });
    }
  },
  on(event, handler) {
    let eventListeners = listeners.get(event);
    if (!eventListeners) {
      eventListeners = /* @__PURE__ */ new Set;
      listeners.set(event, eventListeners);
    }
    eventListeners.add(handler);
    return () => {
      listeners.get(event)?.delete(handler);
    };
  },
  once(event, handler) {
    const wrappedHandler = data => {
      listeners.get(event)?.delete(wrappedHandler);
      handler(data);
    };
    return this.on(event, wrappedHandler);
  },
  off(event) {
    if (event) {
      listeners.delete(event);
    } else {
      listeners.clear();
    }
  }
};

function toRaw(value) {
  const raw = value[REACTIVE_RAW];
  return raw === void 0 ? value : raw;
}

function isPlainObject(value) {
  const prototype = Object.getPrototypeOf(value);
  return prototype === Object.prototype || prototype === null;
}

function snapshot(value, seen) {
  if (value === null || typeof value !== "object") {
    return value;
  }
  const raw = toRaw(value);
  if (seen.has(raw)) {
    return seen.get(raw);
  }
  if (Array.isArray(raw)) {
    const copy = [];
    seen.set(raw, copy);
    for (let index = 0; index < raw.length; index++) {
      copy[index] = snapshot(raw[index], seen);
    }
    return copy;
  }
  if (raw instanceof Date) {
    return new Date(raw.getTime());
  }
  if (raw instanceof RegExp) {
    return new RegExp(raw.source, raw.flags);
  }
  if (raw instanceof Map) {
    const copy = /* @__PURE__ */ new Map;
    seen.set(raw, copy);
    for (const [entryKey, entryValue] of raw) {
      copy.set(snapshot(entryKey, seen), snapshot(entryValue, seen));
    }
    return copy;
  }
  if (raw instanceof Set) {
    const copy = /* @__PURE__ */ new Set;
    seen.set(raw, copy);
    for (const entryValue of raw) {
      copy.add(snapshot(entryValue, seen));
    }
    return copy;
  }
  if (isPlainObject(raw)) {
    const copy = {};
    seen.set(raw, copy);
    for (const key of Object.keys(raw)) {
      copy[key] = snapshot(raw[key], seen);
    }
    return copy;
  }
  return raw;
}

const navigationGuards = [];

function parseQuery(search) {
  const params = new URLSearchParams(search);
  const result = {};
  params.forEach((value, key) => {
    if (!(key in result)) {
      result[key] = value;
    }
  });
  return result;
}

function getFramework() {
  if (typeof PPFramework.navigateTo === "function") {
    return {
      navigate: (url, options) => {
        const routerOptions = {
          replaceHistory: options?.replace
        };
        return PPFramework.navigateTo(url, void 0, routerOptions);
      }
    };
  }
  return null;
}

async function runBeforeNavigateGuards(url, currentUrl) {
  for (const guard of navigationGuards) {
    if (!guard.beforeNavigate) {
      continue;
    }
    const allowed = await guard.beforeNavigate(url, currentUrl);
    if (!allowed) {
      return false;
    }
  }
  return true;
}

function performFullReload(url, replace) {
  if (replace) {
    window.location.replace(url);
  } else {
    window.location.href = url;
  }
}

function performHistoryNavigation(url, replace, scroll, state) {
  const method = replace ? "replaceState" : "pushState";
  window.history[method](state, "", url);
  if (scroll) {
    window.scrollTo(0, 0);
  }
  window.dispatchEvent(new PopStateEvent("popstate", {
    state: state
  }));
}

function runAfterNavigateGuards(url, currentUrl) {
  for (const guard of navigationGuards) {
    guard.afterNavigate?.(url, currentUrl);
  }
}

async function navigate(url, options = {}) {
  const {replace: replace = false, scroll: scroll = true, state: state = null, fullReload: fullReload = false} = options;
  const currentUrl = window.location.href;
  const allowed = await runBeforeNavigateGuards(url, currentUrl);
  if (!allowed) {
    return;
  }
  if (fullReload) {
    performFullReload(url, replace);
    return;
  }
  const framework = getFramework();
  if (framework) {
    await framework.navigate(url, {
      replace: replace,
      scroll: scroll
    });
  } else {
    performHistoryNavigation(url, replace, scroll, state);
  }
  runAfterNavigateGuards(url, currentUrl);
}

function goBack() {
  window.history.back();
}

function goForward() {
  window.history.forward();
}

function go(delta) {
  window.history.go(delta);
}

function currentRoute() {
  const location2 = window.location;
  const searchParams = new URLSearchParams(location2.search);
  return {
    path: location2.pathname,
    query: parseQuery(location2.search),
    hash: location2.hash.replace(/^#/, ""),
    href: location2.href,
    origin: location2.origin,
    getParam(name) {
      return searchParams.get(name);
    },
    hasParam(name) {
      return searchParams.has(name);
    },
    getParams(name) {
      return searchParams.getAll(name);
    }
  };
}

function buildUrl(path, params, hash) {
  const url = new URL(path, window.location.origin);
  if (params) {
    for (const [key, value] of Object.entries(params)) {
      if (value !== null && value !== void 0) {
        url.searchParams.set(key, String(value));
      }
    }
  }
  if (hash) {
    url.hash = hash;
  }
  return url.pathname + url.search + url.hash;
}

async function updateQuery(params, options = {}) {
  const url = new URL(window.location.href);
  for (const [key, value] of Object.entries(params)) {
    if (value === null || value === void 0) {
      url.searchParams.delete(key);
    } else {
      url.searchParams.set(key, value);
    }
  }
  await navigate(url.pathname + url.search + url.hash, {
    ...options,
    scroll: options.scroll ?? false
  });
}

function registerNavigationGuard(guard) {
  navigationGuards.push(guard);
  return () => {
    const index = navigationGuards.indexOf(guard);
    if (index > -1) {
      navigationGuards.splice(index, 1);
    }
  };
}

function matchPath(pattern) {
  const currentPath = window.location.pathname;
  const regexPattern = pattern.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/:([^/]+)/g, "([^/]+)").replace(/\*/g, ".*");
  const regex = new RegExp(`^${regexPattern}$`);
  return regex.test(currentPath);
}

function extractParams(pattern) {
  const currentPath = window.location.pathname;
  const paramNames = [];
  const regexPattern = pattern.replace(/[.+?^${}()|[\]\\]/g, "\\$&").replace(/:([^/]+)/g, (_, name) => {
    paramNames.push(name);
    return "([^/]+)";
  }).replace(/\*/g, ".*");
  const regex = new RegExp(`^${regexPattern}$`);
  const match = currentPath.match(regex);
  if (!match) {
    return null;
  }
  const params = {};
  paramNames.forEach((name, index) => {
    params[name] = match[index + 1];
  });
  return params;
}

const PATTERNS = {
  email: /^[^\s@]+@[^\s@]+\.[^\s@]+$/,
  url: /^https?:\/\/[^\s/$.?#].[^\s]*$/i,
  phone: /^[+]?[(]?[0-9]{1,4}[)]?[-\s./0-9]*$/,
  date: /^\d{4}-\d{2}-\d{2}$/
};

const DEFAULT_MESSAGES = {
  required: "This field is required",
  minLength: "Value is too short",
  maxLength: "Value is too long",
  min: "Value is too small",
  max: "Value is too large",
  pattern: "Invalid format",
  email: "Invalid email address",
  url: "Invalid URL",
  phone: "Invalid phone number",
  date: "Invalid date format (YYYY-MM-DD)"
};

function resolveForm(selector) {
  if (selector instanceof HTMLFormElement) {
    return selector;
  }
  const element = document.querySelector(selector);
  if (element instanceof HTMLFormElement) {
    return element;
  }
  console.warn(`[pk] formData: "${selector}" is not a form element`);
  return null;
}

function formDataToObject(fd) {
  const result = {};
  fd.forEach((value, key) => {
    const arrayMatch = key.match(/^(.+)\[\]$/);
    const actualKey = arrayMatch ? arrayMatch[1] : key;
    if (arrayMatch || result[actualKey] !== void 0) {
      const existing = result[actualKey];
      if (Array.isArray(existing)) {
        existing.push(value);
      } else if (existing !== void 0) {
        result[actualKey] = [ existing, value ];
      } else {
        result[actualKey] = [ value ];
      }
    } else {
      result[actualKey] = value;
    }
  });
  return result;
}

function getStringValue(value) {
  if (value === null || value === void 0) {
    return "";
  }
  return String(value);
}

function validateLength(strValue, rule) {
  if (rule.minLength !== void 0 && strValue.length < rule.minLength) {
    return rule.message ?? `${DEFAULT_MESSAGES.minLength} (minimum ${rule.minLength} characters)`;
  }
  if (rule.maxLength !== void 0 && strValue.length > rule.maxLength) {
    return rule.message ?? `${DEFAULT_MESSAGES.maxLength} (maximum ${rule.maxLength} characters)`;
  }
  return null;
}

function validateNumericRange(value, rule) {
  const numValue = Number(value);
  if (isNaN(numValue)) {
    return null;
  }
  if (rule.min !== void 0 && numValue < rule.min) {
    return rule.message ?? `${DEFAULT_MESSAGES.min} (minimum ${rule.min})`;
  }
  if (rule.max !== void 0 && numValue > rule.max) {
    return rule.message ?? `${DEFAULT_MESSAGES.max} (maximum ${rule.max})`;
  }
  return null;
}

function validatePattern(strValue, rule) {
  if (rule.pattern === void 0) {
    return null;
  }
  const pattern = typeof rule.pattern === "string" ? new RegExp(rule.pattern) : rule.pattern;
  if (!pattern.test(strValue)) {
    return rule.message ?? DEFAULT_MESSAGES.pattern;
  }
  return null;
}

function validateFormat(strValue, rule) {
  if (rule.format === void 0) {
    return null;
  }
  const formatPattern = PATTERNS[rule.format];
  if (!formatPattern.test(strValue)) {
    return rule.message ?? DEFAULT_MESSAGES[rule.format];
  }
  return null;
}

function validateCustom(value, rule) {
  if (rule.custom === void 0) {
    return null;
  }
  const customResult = rule.custom(value);
  if (customResult === false) {
    return rule.message ?? "Validation failed";
  }
  if (typeof customResult === "string") {
    return customResult;
  }
  return null;
}

function validateField(value, rule) {
  const errors = [];
  const strValue = getStringValue(value);
  const isEmpty = strValue.trim() === "";
  if (rule.required && isEmpty) {
    errors.push(rule.message ?? DEFAULT_MESSAGES.required);
    return errors;
  }
  if (isEmpty) {
    return errors;
  }
  const validationResults = [ validateLength(strValue, rule), validateNumericRange(value, rule), validatePattern(strValue, rule), validateFormat(strValue, rule), validateCustom(value, rule) ];
  for (const error of validationResults) {
    if (error !== null) {
      errors.push(error);
    }
  }
  return errors;
}

function formData(selector) {
  const form = resolveForm(selector);
  const fd = form ? new FormData(form) : new FormData;
  const formObject = formDataToObject(fd);
  return {
    toObject() {
      return {
        ...formObject
      };
    },
    toFormData() {
      return form ? new FormData(form) : new FormData;
    },
    toJSON() {
      return JSON.stringify(formObject);
    },
    get(key) {
      return formObject[key];
    },
    has(key) {
      return key in formObject;
    },
    getAll(key) {
      const value = formObject[key];
      if (Array.isArray(value)) {
        return value;
      }
      if (value !== void 0) {
        return [ value ];
      }
      return [];
    }
  };
}

function validate(selector, rules = {}) {
  const form = resolveForm(selector);
  const data = formData(selector);
  const formObject = data.toObject();
  const errors = {};
  let firstInvalidField = null;
  for (const [field, rule] of Object.entries(rules)) {
    const fieldErrors = validateField(formObject[field], rule);
    if (fieldErrors.length > 0) {
      errors[field] = fieldErrors;
      firstInvalidField ??= field;
    }
  }
  const isValid = Object.keys(errors).length === 0;
  return {
    isValid: isValid,
    errors: errors,
    focus() {
      if (!form || !firstInvalidField) {
        return;
      }
      const field = form.elements.namedItem(firstInvalidField);
      if (field instanceof HTMLElement && "focus" in field) {
        field.focus();
      }
    },
    getErrors(field) {
      return errors[field] ?? [];
    },
    hasError(field) {
      return field in errors && errors[field].length > 0;
    }
  };
}

function resetForm(selector) {
  const form = resolveForm(selector);
  if (form) {
    form.reset();
  }
}

function setInputValue(input, value) {
  if (input.type === "checkbox") {
    input.checked = Boolean(value);
  } else if (input.type !== "file") {
    input.value = String(value ?? "");
  }
}

function setRadioNodeListValue(nodeList, value) {
  for (const element of Array.from(nodeList)) {
    if (!(element instanceof HTMLInputElement)) {
      continue;
    }
    if (element.type === "checkbox") {
      element.checked = Array.isArray(value) ? value.includes(element.value) : element.value === String(value);
    } else if (element.type === "radio") {
      element.checked = element.value === String(value);
    }
  }
}

function setSelectValue(select, value) {
  if (select.multiple && Array.isArray(value)) {
    for (const option of Array.from(select.options)) {
      option.selected = value.includes(option.value);
    }
  } else {
    select.value = String(value ?? "");
  }
}

function setFormValues(selector, values) {
  const form = resolveForm(selector);
  if (!form) {
    return;
  }
  for (const [name, value] of Object.entries(values)) {
    const elements = form.elements.namedItem(name);
    if (!elements) {
      continue;
    }
    if (elements instanceof RadioNodeList) {
      setRadioNodeListValue(elements, value);
      continue;
    }
    if (elements instanceof HTMLInputElement) {
      setInputValue(elements, value);
    } else if (elements instanceof HTMLSelectElement) {
      setSelectValue(elements, value);
    } else if (elements instanceof HTMLTextAreaElement) {
      elements.value = String(value ?? "");
    }
  }
}

function resolveElement(target) {
  if (target instanceof Element) {
    return target;
  }
  return document.querySelector(`[p-ref="${target}"]`) ?? document.querySelector(target);
}

function resolveHTMLElement(target) {
  if (target instanceof HTMLElement) {
    return target;
  }
  const byRef = document.querySelector(`[p-ref="${target}"]`);
  if (byRef instanceof HTMLElement) {
    return byRef;
  }
  const bySelector = document.querySelector(target);
  if (bySelector instanceof HTMLElement) {
    return bySelector;
  }
  return null;
}

function calculateDelay(attempt, options) {
  let calculatedDelay;
  if (options.backoff === "linear") {
    calculatedDelay = options.delay * attempt;
  } else {
    calculatedDelay = options.delay * Math.pow(2, attempt - 1);
  }
  return Math.min(calculatedDelay, options.maxDelay);
}

function sleep(ms) {
  return new Promise(resolve => setTimeout(resolve, ms));
}

function isDisableableElement(el) {
  return "disabled" in el;
}

function captureOriginalState(element) {
  return {
    text: element.innerText,
    disabled: isDisableableElement(element) ? element.disabled : false
  };
}

function applyLoadingState(element, className, text, disabled) {
  element.classList.add(className);
  if (text !== void 0) {
    element.innerText = text;
  }
  if (disabled && isDisableableElement(element)) {
    element.disabled = true;
  }
}

function restoreOriginalState(element, className, original, textWasSet, disabled) {
  element.classList.remove(className);
  if (textWasSet) {
    element.innerText = original.text;
  }
  if (disabled && isDisableableElement(element)) {
    element.disabled = original.disabled;
  }
}

async function loading(target, promise, options = {}) {
  const {className: className = "loading", text: text, disabled: disabled = true, minDuration: minDuration = 0, onStart: onStart, onEnd: onEnd} = options;
  const element = resolveHTMLElement(target);
  if (!element) {
    console.warn(`[pk] loading: target "${target}" not found`);
    reportDiagnostic({
      kind: "target-not-found",
      name: String(target),
      source: "piko.ui.loading"
    });
    return promise;
  }
  const originalState = captureOriginalState(element);
  applyLoadingState(element, className, text, disabled);
  onStart?.();
  const startTime = Date.now();
  try {
    const result = await promise;
    const elapsed = Date.now() - startTime;
    if (elapsed < minDuration) {
      await sleep(minDuration - elapsed);
    }
    return result;
  } finally {
    restoreOriginalState(element, className, originalState, text !== void 0, disabled);
    onEnd?.();
  }
}

async function withRetry(operation, options = {}) {
  const {attempts: attempts = 3, backoff: backoff = "exponential", delay: delay2 = 1e3, maxDelay: maxDelay = 3e4, onRetry: onRetry, shouldRetry: shouldRetry = () => true} = options;
  let lastError = null;
  for (let attempt = 1; attempt <= attempts; attempt++) {
    try {
      return await operation();
    } catch (error) {
      lastError = error instanceof Error ? error : new Error(String(error));
      if (attempt === attempts || !shouldRetry(lastError)) {
        throw lastError;
      }
      onRetry?.(attempt, lastError);
      const waitTime = calculateDelay(attempt, {
        backoff: backoff,
        delay: delay2,
        maxDelay: maxDelay
      });
      await sleep(waitTime);
    }
  }
  throw lastError ?? new Error("Retry failed");
}

async function withLoading(target, operation, options = {}) {
  return loading(target, operation(), options);
}

function debounceAsync(handler, delay2) {
  let timeoutId = null;
  let pendingResolve = null;
  let pendingReject = null;
  const debounced = (...args) => {
    if (timeoutId !== null) {
      clearTimeout(timeoutId);
    }
    return new Promise((resolve, reject) => {
      pendingResolve = resolve;
      pendingReject = reject;
      timeoutId = setTimeout(() => {
        void (async () => {
          timeoutId = null;
          try {
            const result = await handler(...args);
            pendingResolve?.(result);
          } catch (error) {
            pendingReject?.(error instanceof Error ? error : new Error(String(error)));
          }
        })();
      }, delay2);
    });
  };
  debounced.cancel = () => {
    if (timeoutId !== null) {
      clearTimeout(timeoutId);
      timeoutId = null;
    }
  };
  return debounced;
}

function throttleAsync(handler, delay2) {
  let lastCall = 0;
  let pendingPromise = null;
  return async (...args) => {
    const now = Date.now();
    if (now - lastCall >= delay2) {
      lastCall = now;
      pendingPromise = handler(...args);
      return pendingPromise;
    }
    if (pendingPromise) {
      return pendingPromise;
    }
    return void 0;
  };
}

function resolveTarget(target) {
  if (target === "*") {
    return document;
  }
  return resolveElement(target);
}

function dispatch(target, eventName, detail, options) {
  const el = resolveTarget(target);
  if (!el) {
    console.warn(`[pk] dispatch: target "${target}" not found`);
    reportDiagnostic({
      kind: "target-not-found",
      name: String(target),
      source: "piko.event.dispatch"
    });
    return;
  }
  const event = new CustomEvent(eventName, {
    detail: detail,
    bubbles: options?.bubbles ?? true,
    composed: options?.composed ?? true
  });
  el.dispatchEvent(event);
}

function listen(target, eventName, callback) {
  const el = resolveTarget(target);
  if (!el) {
    console.warn(`[pk] listen: target "${target}" not found`);
    reportDiagnostic({
      kind: "target-not-found",
      name: String(target),
      source: "piko.event.listen"
    });
    return () => {};
  }
  const handler = e => {
    callback(e);
  };
  el.addEventListener(eventName, handler);
  return () => {
    el.removeEventListener(eventName, handler);
  };
}

function listenOnce(target, eventName, callback) {
  const unsubscribe = listen(target, eventName, event => {
    unsubscribe();
    callback(event);
  });
  return () => {
    unsubscribe();
  };
}

function waitForEvent(target, eventName, timeout2) {
  return new Promise((resolve, reject) => {
    let timeoutId = null;
    const unsubscribe = listenOnce(target, eventName, event => {
      if (timeoutId) {
        clearTimeout(timeoutId);
      }
      resolve(event.detail);
    });
    if (timeout2 !== void 0 && timeout2 > 0) {
      timeoutId = setTimeout(() => {
        unsubscribe();
        reject(new Error(`Timeout waiting for event "${eventName}"`));
      }, timeout2);
    }
  });
}

const browserDOMOperations = {
  createElement(tagName) {
    return document.createElement(tagName);
  },
  createTextNode(data) {
    return document.createTextNode(data);
  },
  createComment(data) {
    return document.createComment(data);
  },
  createDocumentFragment() {
    return document.createDocumentFragment();
  },
  querySelector(selectors) {
    return document.querySelector(selectors);
  },
  querySelectorAll(selectors) {
    return document.querySelectorAll(selectors);
  },
  getElementById(elementId) {
    return document.getElementById(elementId);
  },
  getHead() {
    return document.head;
  },
  getActiveElement() {
    return document.activeElement;
  },
  parseHTML(html) {
    const parser = new DOMParser;
    return parser.parseFromString(html, "text/html");
  }
};

const browserWindowOperations = {
  getLocation() {
    return window.location;
  },
  getLocationOrigin() {
    return window.location.origin;
  },
  getLocationHref() {
    return window.location.href;
  },
  setLocationHref(href) {
    window.location.href = href;
  },
  locationReload() {
    window.location.reload();
  },
  historyPushState(data, unused, url) {
    window.history.pushState(data, unused, url);
  },
  historyReplaceState(data, unused, url) {
    window.history.replaceState(data, unused, url);
  },
  historyBack() {
    window.history.back();
  },
  getHistoryState() {
    return window.history.state;
  },
  addEventListener(type, listener) {
    window.addEventListener(type, listener);
  },
  removeEventListener(type, listener) {
    window.removeEventListener(type, listener);
  },
  getScrollY() {
    return window.scrollY;
  },
  scrollTo(x, y) {
    window.scrollTo(x, y);
  },
  setScrollRestoration(mode) {
    if ("scrollRestoration" in history) {
      history.scrollRestoration = mode;
    }
  },
  getScrollRestoration() {
    if ("scrollRestoration" in history) {
      return history.scrollRestoration;
    }
    return "auto";
  }
};

const browserHTTPOperations = {
  fetch(input, init) {
    return fetch(input, init);
  }
};

const PARTIAL_HISTORY_STATE_KEY = "pkPartials";

const MAX_HISTORY_ARGS = 16;

const MAX_HISTORY_VALUE_LENGTH = 512;

const MAX_HISTORY_URL_LENGTH = 2048;

const MAX_HISTORY_RECORDS = 8;

const MAX_HISTORY_NAME_LENGTH = 256;

const MAX_HISTORY_BASELINE_LENGTH = 2048;

const HISTORY_KEY_PATTERN = /^[A-Za-z][A-Za-z0-9_.-]{0,63}$/;

let shownRecords = [];

const shownRemoteRenders = /* @__PURE__ */ new WeakMap;

function warnHistorySkipped(name, reason) {
  console.warn(`[pk] history for partial "${name}" skipped: ${reason}`);
}

function historyValueToString(value) {
  if (value === null || value === void 0) {
    return null;
  }
  if (typeof value === "string") {
    return value;
  }
  if (typeof value === "boolean") {
    return String(value);
  }
  if (typeof value === "number" && Number.isFinite(value)) {
    return String(value);
  }
  return void 0;
}

function validateHistoryArgs(name, args) {
  const result = /* @__PURE__ */ new Map;
  const entries = Object.entries(args ?? {});
  if (entries.length > MAX_HISTORY_ARGS) {
    warnHistorySkipped(name, `more than ${MAX_HISTORY_ARGS} arguments`);
    return null;
  }
  for (const [key, value] of entries) {
    if (!HISTORY_KEY_PATTERN.test(key)) {
      warnHistorySkipped(name, `argument name "${key.slice(0, MAX_HISTORY_NAME_LENGTH)}" is not allowed in the URL`);
      return null;
    }
    const text = historyValueToString(value);
    if (text === void 0) {
      warnHistorySkipped(name, `argument "${key}" must be a string, finite number or boolean`);
      return null;
    }
    if (text === null) {
      continue;
    }
    if (text.length > MAX_HISTORY_VALUE_LENGTH) {
      warnHistorySkipped(name, `argument "${key}" is longer than ${MAX_HISTORY_VALUE_LENGTH} characters`);
      return null;
    }
    result.set(key, text);
  }
  return result;
}

function isBoundedString(value, maxLength) {
  return typeof value === "string" && value.length <= maxLength;
}

function parseRemoteTarget(value) {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const candidate = value;
  if (!isBoundedString(candidate.src, MAX_HISTORY_URL_LENGTH) || !candidate.src.startsWith("/") || candidate.src.startsWith("//")) {
    return null;
  }
  if (candidate.by !== "partial" && candidate.by !== "id") {
    return null;
  }
  const target = {
    src: candidate.src,
    by: candidate.by
  };
  if (isBoundedString(candidate.querySelector, MAX_HISTORY_NAME_LENGTH)) {
    target.querySelector = candidate.querySelector;
  }
  if (candidate.patchMethod === "replace" || candidate.patchMethod === "morph") {
    target.patchMethod = candidate.patchMethod;
  }
  if (typeof candidate.childrenOnly === "boolean") {
    target.childrenOnly = candidate.childrenOnly;
  }
  return target;
}

function parseRecord(value) {
  if (typeof value !== "object" || value === null) {
    return null;
  }
  const candidate = value;
  if (!isBoundedString(candidate.name, MAX_HISTORY_NAME_LENGTH) || candidate.name === "") {
    return null;
  }
  if (!Array.isArray(candidate.keys) || candidate.keys.length > MAX_HISTORY_ARGS) {
    return null;
  }
  const keys = candidate.keys;
  if (!keys.every(key => typeof key === "string" && HISTORY_KEY_PATTERN.test(key))) {
    return null;
  }
  const record = {
    name: candidate.name,
    keys: keys
  };
  if (isBoundedString(candidate.baseline, MAX_HISTORY_BASELINE_LENGTH)) {
    record.baseline = candidate.baseline;
  }
  if (isBoundedString(candidate.initial, MAX_HISTORY_BASELINE_LENGTH)) {
    record.initial = candidate.initial;
  }
  if (candidate.remote !== void 0) {
    const remote = parseRemoteTarget(candidate.remote);
    if (!remote) {
      return null;
    }
    record.remote = remote;
  }
  return record;
}

function readPartialHistoryRecords(state) {
  if (typeof state !== "object" || state === null) {
    return [];
  }
  const stored = state[PARTIAL_HISTORY_STATE_KEY];
  if (!Array.isArray(stored) || stored.length > MAX_HISTORY_RECORDS) {
    return [];
  }
  const records = [];
  for (const value of stored) {
    const record = parseRecord(value);
    if (!record) {
      return [];
    }
    records.push(record);
  }
  return records;
}

function upsertRecord(records, record) {
  const others = records.filter(existing => existing.name !== record.name);
  if (others.length >= MAX_HISTORY_RECORDS) {
    return null;
  }
  return [ ...others, record ];
}

function copyState(state) {
  if (typeof state !== "object" || state === null) {
    return {};
  }
  return {
    ...state
  };
}

function writePartialHistory(request, windowOps = browserWindowOperations) {
  const {mode: mode, name: name} = request;
  const args = validateHistoryArgs(name, request.args);
  if (!args) {
    return null;
  }
  const currentHref = windowOps.getLocationHref();
  const currentState = windowOps.getHistoryState();
  const currentRecords = readPartialHistoryRecords(currentState);
  const previous = currentRecords.find(record => record.name === name);
  const url = new URL(currentHref);
  for (const key of previous?.keys ?? []) {
    url.searchParams.delete(key);
  }
  for (const [key, value] of args) {
    url.searchParams.set(key, value);
  }
  if (url.href.length > MAX_HISTORY_URL_LENGTH) {
    warnHistorySkipped(name, `the URL would be longer than ${MAX_HISTORY_URL_LENGTH} characters`);
    return null;
  }
  const keys = [ ...args.keys() ];
  const nextRecords = upsertRecord(currentRecords, nextRecord(request, keys, previous));
  if (!nextRecords) {
    warnHistorySkipped(name, `a history entry tracks at most ${MAX_HISTORY_RECORDS} partials`);
    return null;
  }
  const write = {
    mode: mode,
    href: url.href,
    previousHref: currentHref,
    previousState: currentState,
    previousRecords: shownRecords
  };
  const scrollY = windowOps.getScrollY();
  if (mode === "replace") {
    windowOps.historyReplaceState({
      ...copyState(currentState),
      scrollY: scrollY,
      [PARTIAL_HISTORY_STATE_KEY]: nextRecords
    }, "", url.href);
    shownRecords = nextRecords;
    return write;
  }
  const baselineRecords = previous ? currentRecords : upsertRecord(currentRecords, baselineRecord(request, keys));
  windowOps.historyReplaceState({
    ...copyState(currentState),
    scrollY: scrollY,
    [PARTIAL_HISTORY_STATE_KEY]: baselineRecords
  }, "", currentHref);
  windowOps.historyPushState({
    scrollY: scrollY,
    [PARTIAL_HISTORY_STATE_KEY]: nextRecords
  }, "", url.href);
  shownRecords = nextRecords;
  return write;
}

function undoPartialHistory(write, windowOps = browserWindowOperations) {
  if (windowOps.getLocationHref() !== write.href) {
    return;
  }
  if (write.mode === "push") {
    windowOps.historyBack();
    return;
  }
  windowOps.historyReplaceState(write.previousState, "", write.previousHref);
  shownRecords = write.previousRecords;
}

function shownPartialHistoryRecords() {
  return shownRecords;
}

function noteShownPartialHistory(records) {
  shownRecords = records;
}

function nextRecord(request, keys, previous) {
  const record = {
    name: request.name,
    keys: keys,
    remote: request.remote
  };
  const initial = previous ? previous.initial ?? previous.baseline : request.baseline;
  if (initial !== void 0 && initial.length <= MAX_HISTORY_BASELINE_LENGTH) {
    record.initial = initial;
  }
  return record;
}

function baselineRecord(request, keys) {
  const record = {
    name: request.name,
    keys: keys,
    remote: request.remote
  };
  if (request.baseline !== void 0 && request.baseline.length <= MAX_HISTORY_BASELINE_LENGTH) {
    record.baseline = request.baseline;
  }
  return record;
}

function restoredArgs(record, location2) {
  const args = Object.fromEntries(new URLSearchParams(record.baseline ?? ""));
  const query = new URLSearchParams(location2.search);
  for (const key of record.keys) {
    const value = query.get(key);
    if (value !== null) {
      args[key] = value;
    }
  }
  return args;
}

function canonicalQuery(args) {
  const params = new URLSearchParams(args);
  params.sort();
  return params.toString();
}

function remoteRenderKey(src, args) {
  const textArgs = {};
  for (const [key, value] of Object.entries(args ?? {})) {
    textArgs[key] = String(value);
  }
  return `${src}?${canonicalQuery(textArgs)}`;
}

function beginRemoteRender(element) {
  const shown = shownRemoteRenders.get(element);
  shownRemoteRenders.delete(element);
  return shown;
}

function settleRemoteRender(element, key) {
  if (key === void 0) {
    shownRemoteRenders.delete(element);
    return;
  }
  shownRemoteRenders.set(element, key);
}

function findRemoteTarget(record, remote) {
  if (remote.by === "id") {
    return document.getElementById(record.name);
  }
  return partial(record.name).element;
}

function planRender(record, args, remoteRender) {
  if (record.remote) {
    return planRemoteRender(record, record.remote, args, remoteRender);
  }
  const handle = partial(record.name);
  const element = handle.element;
  if (!element) {
    return null;
  }
  const current = Object.fromEntries(new URLSearchParams(element.getAttribute("partial_props") ?? ""));
  if (!hasInFlightReload(element) && canonicalQuery(current) === canonicalQuery(args)) {
    return () => Promise.resolve();
  }
  return () => handle.reloadWithOptions({
    data: args
  });
}

function planRemoteRender(record, remote, args, remoteRender) {
  const element = findRemoteTarget(record, remote);
  if (!element || !remoteRender) {
    return null;
  }
  if (shownRemoteRenders.get(element) === remoteRenderKey(remote.src, args)) {
    return () => Promise.resolve();
  }
  return async () => {
    const rendered = await remoteRender({
      src: remote.src,
      args: args,
      patchLocation: element,
      querySelector: remote.querySelector,
      patchMethod: remote.patchMethod,
      childrenOnly: remote.childrenOnly
    });
    if (!rendered) {
      throw new Error(`Remote render of "${record.name}" from ${remote.src} failed`);
    }
  };
}

function planReset(record, remoteRender) {
  const initial = record.initial ?? record.baseline;
  if (initial === void 0) {
    return null;
  }
  return planRender(record, Object.fromEntries(new URLSearchParams(initial)), remoteRender);
}

function createPartialHistoryRestorer(remoteRender) {
  return (records, location2, previousRecords = []) => {
    const plans = [];
    for (const record of records) {
      const plan = planRender(record, restoredArgs(record, location2), remoteRender);
      if (!plan) {
        return null;
      }
      plans.push(plan);
    }
    const restoredNames = new Set(records.map(record => record.name));
    for (const record of previousRecords) {
      if (restoredNames.has(record.name)) {
        continue;
      }
      const plan = planReset(record, remoteRender);
      if (!plan) {
        return null;
      }
      plans.push(plan);
    }
    return Promise.all(plans.map(plan => plan())).then(() => void 0);
  };
}

const RETRY_BACKOFF_BASE_MS = 1e3;

const debounceRegistry = /* @__PURE__ */ new Map;

function delay$1(ms) {
  return new Promise(resolve => setTimeout(resolve, ms));
}

function toStringRecord(args) {
  if (!args) {
    return void 0;
  }
  const result = {};
  for (const [key, value] of Object.entries(args)) {
    if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") {
      result[key] = value;
    } else if (value !== null && value !== void 0) {
      result[key] = String(value);
    }
  }
  return result;
}

function sanitiseHTML(html) {
  const template = document.createElement("template");
  template.innerHTML = html;
  template.content.querySelectorAll("script").forEach(s => s.remove());
  template.content.querySelectorAll("*").forEach(el => {
    for (const attr of Array.from(el.attributes)) {
      if (attr.name.startsWith("on")) {
        el.removeAttribute(attr.name);
      }
    }
  });
  const container = document.createElement("div");
  container.appendChild(template.content.cloneNode(true));
  return container.innerHTML;
}

function applyOptimisticUpdate(element, optimistic) {
  if (typeof optimistic === "string") {
    element.innerHTML = sanitiseHTML(optimistic);
  } else if (typeof optimistic === "object" && optimistic !== null) {
    const opts = optimistic;
    if (typeof opts.innerHTML === "string") {
      element.innerHTML = sanitiseHTML(opts.innerHTML);
    }
    if (typeof opts.className === "string") {
      element.className = opts.className;
    }
    if (typeof opts.addClass === "string") {
      element.classList.add(opts.addClass);
    }
    if (typeof opts.removeClass === "string") {
      element.classList.remove(opts.removeClass);
    }
  }
}

async function dispatchReload(handle, options) {
  const {args: args, mode: mode, ownedAttrs: ownedAttrs, preserveAttrs: preserveAttrs} = options;
  const data = toStringRecord(args);
  if (mode !== void 0 || ownedAttrs !== void 0 || preserveAttrs !== void 0) {
    await handle.reloadWithOptions({
      data: data,
      mode: mode,
      ownedAttrs: ownedAttrs,
      preserveAttrs: preserveAttrs
    });
    return;
  }
  await handle.reload(data);
}

async function executeReload(handle, options, retriesLeft, maxRetries) {
  const {loading: loading2 = true, optimistic: optimistic, onSuccess: onSuccess, onError: onError} = options;
  try {
    if (optimistic !== void 0 && handle.element) {
      applyOptimisticUpdate(handle.element, optimistic);
    }
    if (loading2 && handle.element) {
      applyLoadingIndicator(handle.element);
    }
    await dispatchReload(handle, options);
    onSuccess?.(handle.element?.innerHTML ?? "");
  } catch (error) {
    if (retriesLeft > 0) {
      const backoffDelay = Math.pow(2, maxRetries - retriesLeft) * RETRY_BACKOFF_BASE_MS;
      await delay$1(backoffDelay);
      return executeReload(handle, options, retriesLeft - 1, maxRetries);
    }
    console.error(`[pk] Failed to reload partial after ${maxRetries} retries:`, {
      name: handle.element?.getAttribute("data-partial"),
      error: error
    });
    onError?.(error);
    throw error;
  } finally {
    if (loading2 && handle.element) {
      removeLoadingIndicator(handle.element);
    }
  }
}

function recordReloadHistory(handle, name, mode, args) {
  const partialName = handle.element?.getAttribute("partial_name");
  if (!partialName) {
    console.warn(`[pk] reloadPartial: history for partial "${name}" skipped: the partial has no partial_name`);
    return null;
  }
  return writePartialHistory({
    mode: mode,
    name: partialName,
    args: args,
    baseline: handle.element?.getAttribute("partial_props") ?? ""
  });
}

function ignoreReportedFailure() {
  return void 0;
}

async function reloadPartial(nameOrElement, options = {}) {
  const handle = partial(nameOrElement);
  const name = typeof nameOrElement === "string" ? nameOrElement : nameOrElement.getAttribute("partial_name") ?? "unknown";
  if (!handle.element) {
    console.warn(`[pk] reloadPartial: partial "${name}" not found`);
    reportDiagnostic({
      kind: "partial-not-found",
      name: name,
      source: "piko.partials.reload"
    });
    return;
  }
  const {retry: retry = 0, debounce: debounceMs, history: history2, ...reloadOpts} = options;
  const run = async () => {
    const historyWrite = history2 ? recordReloadHistory(handle, name, history2, reloadOpts.args) : null;
    try {
      await executeReload(handle, reloadOpts, retry, retry);
    } catch (error) {
      if (historyWrite) {
        undoPartialHistory(historyWrite);
      }
      throw error;
    }
  };
  if (debounceMs && debounceMs > 0) {
    let debounced = debounceRegistry.get(name);
    if (!debounced) {
      const created = {
        latest: run,
        trigger: () => void 0
      };
      created.trigger = debounce(() => {
        created.latest().catch(ignoreReportedFailure);
      }, debounceMs);
      debounced = created;
      debounceRegistry.set(name, debounced);
    }
    debounced.latest = run;
    debounced.trigger();
    return;
  }
  return run();
}

async function reloadGroup(names, options = {}) {
  const {concurrency: concurrency = "parallel", args: args, loading: loading2, onProgress: onProgress, mode: mode, ownedAttrs: ownedAttrs, preserveAttrs: preserveAttrs} = options;
  const forwarded = {
    args: args,
    loading: loading2,
    mode: mode,
    ownedAttrs: ownedAttrs,
    preserveAttrs: preserveAttrs
  };
  if (concurrency === "parallel") {
    const promises = names.map((name, index) => reloadPartial(name, forwarded).then(() => {
      onProgress?.(index + 1, names.length);
    }));
    await Promise.all(promises);
    return;
  }
  for (let i = 0; i < names.length; i++) {
    await reloadPartial(names[i], forwarded);
    onProgress?.(i + 1, names.length);
  }
}

function autoRefresh(name, options) {
  const {interval: interval, when: when, onError: onError = "retry", maxRetries: maxRetries = 3, mode: mode, ownedAttrs: ownedAttrs, preserveAttrs: preserveAttrs} = options;
  const forwarded = {
    mode: mode,
    ownedAttrs: ownedAttrs,
    preserveAttrs: preserveAttrs
  };
  let intervalId = null;
  let retryCount = 0;
  let stopped = false;
  const refresh = async () => {
    if (stopped) {
      return;
    }
    if (when && !when()) {
      return;
    }
    try {
      await reloadPartial(name, forwarded);
      retryCount = 0;
    } catch (error) {
      retryCount++;
      console.warn(`[pk] autoRefresh "${name}" failed (attempt ${retryCount}/${maxRetries}):`, error);
      if (onError === "stop" || retryCount >= maxRetries) {
        if (intervalId !== null) {
          clearInterval(intervalId);
          intervalId = null;
        }
        stopped = true;
        console.error(`[pk] autoRefresh "${name}" stopped after ${retryCount} failures`);
      }
    }
  };
  intervalId = setInterval(() => void refresh(), interval);
  return () => {
    stopped = true;
    if (intervalId !== null) {
      clearInterval(intervalId);
      intervalId = null;
    }
  };
}

async function reloadCascade(tree, options = {}) {
  const {args: args, onNodeComplete: onNodeComplete, mode: mode, ownedAttrs: ownedAttrs, preserveAttrs: preserveAttrs} = options;
  await reloadPartial(tree.name, {
    args: args,
    mode: mode,
    ownedAttrs: ownedAttrs,
    preserveAttrs: preserveAttrs
  });
  onNodeComplete?.(tree.name);
  if (tree.children && tree.children.length > 0) {
    await Promise.all(tree.children.map(child => reloadCascade(child, options)));
  }
}

const MAX_RECONNECT_BACKOFF_MULTIPLIER = 5;

function parseSSEData(data) {
  if (typeof data === "string") {
    try {
      return JSON.parse(data);
    } catch {}
  }
  return data;
}

function createMessageHandler(state, name, onMessage) {
  return event => {
    if (state.stopped) {
      return;
    }
    const data = parseSSEData(event.data);
    if (onMessage) {
      onMessage(data);
    } else {
      void reloadPartial(name);
    }
  };
}

function createErrorHandler(state, url, onError, reconnectDelay, maxReconnects, onClose, connect) {
  return () => {
    if (state.stopped) {
      return;
    }
    state.eventSource?.close();
    state.eventSource = null;
    if (onError === "stop") {
      state.stopped = true;
      console.error(`[pk] SSE connection to "${url}" failed, stopping`);
      onClose?.();
      return;
    }
    if (state.reconnectCount < maxReconnects) {
      state.reconnectCount++;
      const delay2 = reconnectDelay * Math.min(state.reconnectCount, MAX_RECONNECT_BACKOFF_MULTIPLIER);
      console.warn(`[pk] SSE connection to "${url}" lost, reconnecting in ${delay2}ms (attempt ${state.reconnectCount}/${maxReconnects})`);
      state.reconnectTimeout = setTimeout(() => {
        if (!state.stopped) {
          connect();
        }
      }, delay2);
    } else {
      state.stopped = true;
      console.error(`[pk] SSE connection to "${url}" failed after ${maxReconnects} attempts`);
      onClose?.();
    }
  };
}

function subscribeToUpdates(name, options) {
  return startConnection(name, options).unsubscribe;
}

function startConnection(name, options) {
  const {url: url, onMessage: onMessage, onError: onError = "reconnect", reconnectDelay: reconnectDelay = 3e3, maxReconnects: maxReconnects = 10, eventTypes: eventTypes = [ "message" ], onOpen: onOpen, onClose: onClose} = options;
  const state = {
    eventSource: null,
    reconnectCount: 0,
    reconnectTimeout: null,
    stopped: false
  };
  const handleMessage = createMessageHandler(state, name, onMessage);
  const connect = () => {
    if (state.stopped) {
      return;
    }
    try {
      state.eventSource = new EventSource(url);
      state.eventSource.onopen = () => {
        state.reconnectCount = 0;
        onOpen?.();
      };
      state.eventSource.onerror = createErrorHandler(state, url, onError, reconnectDelay, maxReconnects, onClose, connect);
      for (const eventType of eventTypes) {
        state.eventSource.addEventListener(eventType, handleMessage);
      }
    } catch (error) {
      console.error(`[pk] Failed to create SSE connection to "${url}":`, {
        error: error
      });
      state.eventSource = null;
    }
  };
  connect();
  const unsubscribe = () => {
    state.stopped = true;
    if (state.reconnectTimeout) {
      clearTimeout(state.reconnectTimeout);
    }
    state.eventSource?.close();
    onClose?.();
  };
  return {
    unsubscribe: unsubscribe,
    state: state
  };
}

function createSSESubscription(name, options) {
  let connectionState = "connecting";
  const connection = startConnection(name, {
    ...options,
    onOpen: () => {
      connectionState = "open";
      options.onOpen?.();
    },
    onClose: () => {
      connectionState = "closed";
      options.onClose?.();
    }
  });
  return {
    unsubscribe: connection.unsubscribe,
    get state() {
      return connectionState;
    },
    get reconnectCount() {
      return connection.state.reconnectCount;
    }
  };
}

const DEFAULT_IDLE_CALLBACK_TIMEOUT_MS = 50;

function whenVisible(target, callback, options = {}) {
  const {threshold: threshold = 0, root: root = null, rootMargin: rootMargin = "0px", once: triggerOnce = true} = options;
  const element = resolveElement(target);
  if (!element) {
    console.warn(`[pk] whenVisible: target "${target}" not found`);
    reportDiagnostic({
      kind: "target-not-found",
      name: String(target),
      source: "piko.util.whenVisible"
    });
    return () => {};
  }
  const observer = new IntersectionObserver(entries => {
    for (const entry of entries) {
      if (entry.isIntersecting) {
        callback(entry);
        if (triggerOnce) {
          observer.disconnect();
        }
      } else if (!triggerOnce) {
        callback(entry);
      }
    }
  }, {
    threshold: threshold,
    root: root,
    rootMargin: rootMargin
  });
  observer.observe(element);
  return () => {
    observer.disconnect();
  };
}

function withAbortSignal(operation) {
  const controller = new AbortController;
  return {
    promise: operation(controller.signal),
    abort: () => controller.abort(),
    signal: controller.signal
  };
}

function timeout(ms) {
  let timeoutId = null;
  let rejectFn = null;
  const promise = new Promise((resolve, reject) => {
    rejectFn = reject;
    timeoutId = setTimeout(resolve, ms);
  });
  return {
    promise: promise,
    cancel: () => {
      if (timeoutId !== null) {
        clearTimeout(timeoutId);
        timeoutId = null;
        rejectFn?.(new Error("Timeout cancelled"));
      }
    }
  };
}

function poll(operation, options) {
  const {interval: interval, until: until, maxAttempts: maxAttempts, onPoll: onPoll, onStop: onStop} = options;
  let stopped = false;
  let attempt = 0;
  let timeoutId = null;
  const runPoll = async () => {
    if (stopped) {
      return;
    }
    attempt++;
    try {
      const result = await operation();
      onPoll?.(result, attempt);
      if (until) {
        const shouldStop = await until();
        if (shouldStop) {
          stopped = true;
          onStop?.("condition");
          return;
        }
      }
      if (maxAttempts !== void 0 && attempt >= maxAttempts) {
        stopped = true;
        onStop?.("maxAttempts");
        return;
      }
      timeoutId = setTimeout(() => {
        void runPoll();
      }, interval);
    } catch (error) {
      console.error("[pk] poll error:", {
        fn: operation.name || "anonymous",
        interval: interval,
        stopped: stopped,
        error: error
      });
      if (!stopped) {
        timeoutId = setTimeout(() => {
          void runPoll();
        }, interval);
      }
    }
  };
  void runPoll();
  return () => {
    stopped = true;
    if (timeoutId !== null) {
      clearTimeout(timeoutId);
      timeoutId = null;
    }
    onStop?.("manual");
  };
}

function watchMutations(target, callback, options = {}) {
  const {childList: childList = true, attributes: attributes = false, characterData: characterData = false, subtree: subtree = false, attributeFilter: attributeFilter} = options;
  const element = resolveElement(target);
  if (!element) {
    console.warn(`[pk] watchMutations: target "${target}" not found`);
    reportDiagnostic({
      kind: "target-not-found",
      name: String(target),
      source: "piko.util.watchMutations"
    });
    return () => {};
  }
  const observer = new MutationObserver(callback);
  observer.observe(element, {
    childList: childList,
    attributes: attributes,
    characterData: characterData,
    subtree: subtree,
    attributeFilter: attributeFilter
  });
  return () => {
    observer.disconnect();
  };
}

function whenIdle(task, options) {
  if ("requestIdleCallback" in window) {
    const id2 = window.requestIdleCallback(task, options);
    return () => window.cancelIdleCallback(id2);
  }
  const timeoutMs = options?.timeout ?? DEFAULT_IDLE_CALLBACK_TIMEOUT_MS;
  const id = setTimeout(() => task(), timeoutMs);
  return () => clearTimeout(id);
}

function nextFrame() {
  return new Promise(resolve => {
    requestAnimationFrame(resolve);
  });
}

async function waitFrames(count) {
  for (let i = 0; i < count; i++) {
    await nextFrame();
  }
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return {
    promise: promise,
    resolve: resolve,
    reject: reject
  };
}

function once(factory) {
  let called = false;
  let result;
  return () => {
    if (!called) {
      called = true;
      result = factory();
    }
    return result;
  };
}

const runtimeKey = /* @__PURE__ */ Symbol.for("piko.debug.trace.runtime/1");

const runtimes = globalThis;

const traceRuntime = runtimes[runtimeKey] ??= {
  active: void 0
};

const CORRELATION_HEADER = "X-Piko-Debug-Correlation";

const MAX_CORRELATION_PREFIX_LENGTH = 220;

const MAX_CORRELATION_LENGTH = 256;

const UNSAFE_CORRELATION_CHARACTERS = /[^A-Za-z0-9._:-]/gu;

const HIGH_SURROGATE_START = 55296;

const HIGH_SURROGATE_END = 56319;

const TRACE_ID_PATTERN = /^[0-9a-f]{32}$/;

const SPAN_ID_PATTERN = /^[0-9a-f]{16}$/;

let requestSequence = 0;

function truncateText(value, maxLength) {
  if (value.length <= maxLength) {
    return value;
  }
  let end = Math.max(0, maxLength);
  const lastCode = value.charCodeAt(end - 1);
  if (end > 0 && lastCode >= HIGH_SURROGATE_START && lastCode <= HIGH_SURROGATE_END) {
    end--;
  }
  return value.slice(0, end);
}

function debugTracer() {
  return traceRuntime.active;
}

function debugSpan(name, detail) {
  const tracer = debugTracer();
  if (!tracer) {
    return void 0;
  }
  const start = performance.now();
  const context = tracer.captureContext() ?? null;
  return () => {
    tracer.recordSpan(name, performance.now() - start, detail, context);
  };
}

function debugBind(callback) {
  const tracer = debugTracer();
  if (!tracer) {
    return callback;
  }
  const context = tracer.captureContext();
  return function(...args) {
    return tracer.withContext(context, () => callback.apply(this, args));
  };
}

function debugContext() {
  return debugTracer()?.captureContext();
}

function debugRun(context, callback) {
  const tracer = debugTracer();
  return tracer ? tracer.withContext(context, callback) : callback();
}

function buildCorrelationID(context) {
  let candidate;
  if (context.request_id === void 0) {
    const parts = [ context.session, context.navigation, context.input_id, context.operation ].filter(part => part !== void 0).join(".");
    candidate = `${truncateText(parts, MAX_CORRELATION_PREFIX_LENGTH)}.${++requestSequence}`;
  } else {
    candidate = context.request_id;
  }
  return candidate.replace(UNSAFE_CORRELATION_CHARACTERS, "_").slice(0, MAX_CORRELATION_LENGTH);
}

function addTraceParent(headers, context) {
  if (headers.has("traceparent")) {
    return;
  }
  const traceID = context.trace_id ?? "";
  const spanID = context.span_id ?? "";
  if (TRACE_ID_PATTERN.test(traceID) && SPAN_ID_PATTERN.test(spanID)) {
    headers.set("traceparent", `00-${traceID}-${spanID}-01`);
  }
}

function debugRequest(url, headers) {
  const tracer = debugTracer();
  if (!tracer) {
    return headers;
  }
  let target;
  try {
    target = new URL(url, location.href);
  } catch {
    return headers;
  }
  if (target.origin !== location.origin) {
    return headers;
  }
  const context = tracer.captureContext();
  if (!context) {
    return headers;
  }
  try {
    const result = new Headers(headers);
    const requestID = buildCorrelationID(context);
    if (requestID !== "" && !result.has(CORRELATION_HEADER)) {
      result.set(CORRELATION_HEADER, requestID);
    }
    tracer.recordSpan("request.initiated", 0, target.pathname, {
      ...context,
      request_id: result.get(CORRELATION_HEADER) ?? requestID
    });
    addTraceParent(result, context);
    return result;
  } catch {
    return headers;
  }
}

const MAX_TRACE_ENTRIES = 1e3;

const MAX_TRACE_MARKERS = 256;

const MAX_SPAN_NAME = 128;

const MAX_SPAN_DETAIL = 256;

const MAX_CONTEXT_STRING = 256;

const MAX_COMPONENT_NAME = 128;

const MAX_METADATA_NODES = 128;

const MAX_METADATA_DEPTH = 3;

const MAX_METADATA_KEYS = 32;

const MAX_METADATA_STRING = 256;

const MAX_METADATA_KEY = 128;

const HOST_CONTEXT_KEYS = [ "session", "navigation", "input_id", "operation", "client", "host_mono_ns", "request_id", "trace_id", "span_id" ];

const HOST_CONTEXT_KEY = /* @__PURE__ */ Symbol.for("piko.debug.context");

const TRACE_KEY = /* @__PURE__ */ Symbol.for("piko.debug.trace");

class BoundedLog {
  constructor(capacity) {
    this.capacity = capacity;
    this.items = [];
    this.start = 0;
  }
  push(item) {
    if (this.items.length < this.capacity) {
      this.items.push(item);
      return false;
    }
    this.items[this.start] = item;
    this.start = (this.start + 1) % this.capacity;
    return true;
  }
  toArray() {
    if (this.start === 0) {
      return [ ...this.items ];
    }
    return [ ...this.items.slice(this.start), ...this.items.slice(0, this.start) ];
  }
  unordered() {
    return this.items;
  }
  clear() {
    this.items = [];
    this.start = 0;
  }
}

function boundedMetadata(input) {
  let budget = MAX_METADATA_NODES;
  const seen = /* @__PURE__ */ new WeakSet;
  function copy(value, depth) {
    if (--budget < 0) {
      return "[truncated]";
    }
    if (typeof value === "string") {
      return truncateText(value, MAX_METADATA_STRING);
    }
    if (value === null || typeof value === "number" || typeof value === "boolean" || value === void 0) {
      return value;
    }
    if (typeof value !== "object") {
      return `[${typeof value}]`;
    }
    if (depth >= MAX_METADATA_DEPTH || seen.has(value)) {
      return "[object]";
    }
    seen.add(value);
    const result = /* @__PURE__ */ Object.create(null);
    try {
      for (const key of Object.getOwnPropertyNames(value).slice(0, MAX_METADATA_KEYS)) {
        if (budget <= 0) {
          break;
        }
        const descriptor = Object.getOwnPropertyDescriptor(value, key);
        result[truncateText(key, MAX_METADATA_KEY)] = descriptor && "value" in descriptor ? copy(descriptor.value, depth + 1) : "[accessor]";
      }
    } catch {
      return "[uninspectable]";
    }
    return result;
  }
  return copy(input, 0);
}

class PKTracer {
  constructor() {
    this.enabled = false;
    this.inspectionHeld = false;
    this.config = {
      partialReloads: true,
      events: true,
      handlers: true,
      sse: true
    };
    this.entries = new BoundedLog(MAX_TRACE_ENTRIES);
    this.dropped = 0;
    this.sequence = 0;
    this.markers = new BoundedLog(MAX_TRACE_MARKERS);
    this.markerDropped = 0;
    this.contextActive = false;
  }
  captureContext() {
    if (!this.enabled) {
      return void 0;
    }
    if (this.contextActive) {
      return this.currentContext;
    }
    const source = globalThis[HOST_CONTEXT_KEY];
    if (!source || typeof source !== "object") {
      return void 0;
    }
    const result = {};
    for (const key of HOST_CONTEXT_KEYS) {
      const descriptor = Object.getOwnPropertyDescriptor(source, key);
      if (!descriptor || !("value" in descriptor)) {
        continue;
      }
      const value = descriptor.value;
      if (typeof value === "string") {
        result[key] = truncateText(value, MAX_CONTEXT_STRING);
      } else if (typeof value === "number") {
        result[key] = value;
      }
    }
    return result;
  }
  withContext(context, callback) {
    const previous = this.currentContext;
    const active = this.contextActive;
    this.currentContext = context;
    this.contextActive = true;
    try {
      return callback();
    } finally {
      this.currentContext = previous;
      this.contextActive = active;
    }
  }
  mark(name, detail) {
    if (!this.enabled) {
      return;
    }
    const marker = {
      name: truncateText(name, MAX_SPAN_NAME),
      sequence: ++this.sequence,
      timestamp: Date.now(),
      detail: detail === void 0 ? void 0 : truncateText(detail, MAX_SPAN_DETAIL),
      context: this.captureContext()
    };
    if (this.markers.push(marker)) {
      this.markerDropped++;
    }
    this.addEntry({
      type: "marker",
      ...marker
    });
  }
  countDOM(kind, count = 1) {
    if (this.enabled && this.dom) {
      this.dom[kind] = (this.dom[kind] ?? 0) + count;
    }
  }
  beginDOM(component) {
    if (!this.enabled) {
      return void 0;
    }
    const previous = this.dom;
    const counts = {};
    this.dom = counts;
    const context = this.captureContext();
    return () => {
      this.dom = previous;
      this.addEntry({
        type: "runtime",
        name: "render.dom",
        timestamp: Date.now(),
        context: context,
        metadata: {
          component: truncateText(component, MAX_COMPONENT_NAME),
          operations: counts
        }
      });
    };
  }
  snapshot() {
    return {
      schema: "piko.debug.trace/2",
      entries: this.getEntries(),
      dropped: this.dropped,
      enabled: this.enabled,
      markers: this.markers.toArray().map(marker => ({
        ...marker
      })),
      marker_dropped: this.markerDropped,
      sequence: this.sequence,
      clock: "Date.now timestamps; performance.now durations (simulation clock in some native hosts)"
    };
  }
  recordSpan(name, duration, detail, context) {
    if (!this.enabled) {
      return;
    }
    this.addEntry({
      type: "runtime",
      name: truncateText(name, MAX_SPAN_NAME),
      duration: duration,
      timestamp: Date.now(),
      context: context === void 0 ? this.captureContext() : context ?? void 0,
      metadata: {
        detail: detail === void 0 ? void 0 : truncateText(detail, MAX_SPAN_DETAIL)
      }
    });
  }
  enable(config) {
    this.enabled = true;
    traceRuntime.active = traceInspectionHandle;
    if (config) {
      this.config = {
        ...this.config,
        ...config
      };
    }
    console.log("%c[Piko] Tracing enabled", "color: #29e; font-weight: bold", this.config);
  }
  disable() {
    if (this.inspectionHeld) {
      return;
    }
    this.enabled = false;
    traceRuntime.active = void 0;
    console.log("%c[Piko] Tracing disabled", "color: #999");
  }
  enableInspection(config) {
    this.inspectionHeld = true;
    this.enable(config);
  }
  disableInspection() {
    this.inspectionHeld = false;
    this.disable();
  }
  isEnabled() {
    return this.enabled;
  }
  clear() {
    this.entries.clear();
    this.dropped = 0;
    this.markers.clear();
    this.markerDropped = 0;
  }
  getEntries() {
    return this.entries.toArray();
  }
  getMetrics() {
    const metrics = /* @__PURE__ */ new Map;
    for (const entry of this.entries.unordered()) {
      let m = metrics.get(entry.name);
      if (!m) {
        m = {
          count: 0,
          totalDuration: 0,
          maxDuration: 0,
          minDuration: Infinity
        };
        metrics.set(entry.name, m);
      }
      m.count++;
      if (entry.duration !== void 0) {
        m.totalDuration += entry.duration;
        m.maxDuration = Math.max(m.maxDuration, entry.duration);
        m.minDuration = Math.min(m.minDuration, entry.duration);
      }
    }
    return Object.fromEntries(Array.from(metrics.entries()).map(([name, m]) => [ name, {
      count: m.count,
      avgDuration: m.count > 0 ? m.totalDuration / m.count : 0,
      maxDuration: m.maxDuration,
      minDuration: m.minDuration === Infinity ? 0 : m.minDuration
    } ]));
  }
  addEntry(entry) {
    entry.name = truncateText(entry.name, MAX_SPAN_NAME);
    entry.metadata = boundedMetadata(entry.metadata);
    if (!Object.prototype.hasOwnProperty.call(entry, "context")) {
      entry.context = this.captureContext();
    }
    if (this.entries.push(entry)) {
      this.dropped++;
    }
  }
  tracePartialReload(name, duration, args) {
    if (!this.enabled || !this.config.partialReloads) {
      return;
    }
    this.addEntry({
      type: "partial",
      name: name,
      duration: duration,
      timestamp: Date.now(),
      metadata: args
    });
    console.log(`%c[Piko] Partial Reload: "${name}" (${duration.toFixed(1)}ms)`, "color: #29e; font-weight: bold", args ? `\n  Args: ${JSON.stringify(boundedMetadata(args))}` : "");
  }
  traceEvent(eventName, source, payload) {
    if (!this.enabled || !this.config.events) {
      return;
    }
    this.addEntry({
      type: "event",
      name: eventName,
      timestamp: Date.now(),
      metadata: {
        source: source,
        payload: payload
      }
    });
    console.log(`%c[Piko] Event: "${eventName}"`, "color: #4a4; font-weight: bold", `\n  Source: ${source}`, payload !== void 0 ? `\n  Payload: ${JSON.stringify(boundedMetadata(payload))}` : "");
  }
  traceHandler(handlerName, duration, result) {
    if (!this.enabled || !this.config.handlers) {
      return;
    }
    this.addEntry({
      type: "handler",
      name: handlerName,
      duration: duration,
      timestamp: Date.now(),
      metadata: result !== void 0 ? {
        result: result
      } : void 0
    });
    console.log(`%c[Piko] Handler: "${handlerName}" (${duration.toFixed(1)}ms)`, "color: #a4a; font-weight: bold");
  }
  traceSSE(url, event, data) {
    if (!this.enabled || !this.config.sse) {
      return;
    }
    this.addEntry({
      type: "sse",
      name: url,
      timestamp: Date.now(),
      metadata: {
        event: event,
        data: data
      }
    });
    const colours = {
      connect: "color: #4a4",
      disconnect: "color: #a44",
      message: "color: #29e",
      error: "color: #f44"
    };
    console.log(`%c[Piko] SSE ${event}: "${url}"`, `${colours[event]}; font-weight: bold`, data !== void 0 ? `\n  Data: ${JSON.stringify(boundedMetadata(data))}` : "");
  }
}

function createInspectionHandle(tracer) {
  return {
    hookVersion: 1,
    isEnabled: () => tracer.isEnabled(),
    enable: config => {
      tracer.enableInspection(config);
    },
    disable: () => tracer.disableInspection(),
    clear: () => tracer.clear(),
    snapshot: () => tracer.snapshot(),
    recordSpan: (name, duration, detail, context) => tracer.recordSpan(name, duration, detail, context),
    captureContext: () => tracer.captureContext(),
    withContext: (context, callback) => tracer.withContext(context, callback),
    mark: (name, detail) => tracer.mark(name, detail),
    countDOM: (kind, count) => tracer.countDOM(kind, count),
    beginDOM: component => tracer.beginDOM(component)
  };
}

const trace = new PKTracer;

const traceInspectionHandle = createInspectionHandle(trace);

Object.defineProperty(globalThis, TRACE_KEY, {
  value: traceInspectionHandle,
  configurable: true
});

function traceLog(name, data) {
  if (!trace.isEnabled()) {
    return;
  }
  trace.traceEvent(name, "manual", data);
}

function traceAsync(name, operation) {
  return async () => {
    const start = performance.now();
    try {
      return await operation();
    } finally {
      const duration = performance.now() - start;
      trace.traceHandler(name, duration);
    }
  };
}

const activeRefreshers = /* @__PURE__ */ new Map;

function processElement(el) {
  if (activeRefreshers.has(el)) {
    return;
  }
  const intervalStr = el.dataset.autoRefresh;
  const partialName = el.dataset.partial;
  if (!intervalStr || !partialName) {
    return;
  }
  const interval = parseInt(intervalStr, 10);
  if (isNaN(interval) || interval <= 0) {
    console.warn(`[pk] Invalid auto-refresh interval: "${intervalStr}" on element`, el);
    return;
  }
  const whenCondition = el.dataset.autoRefreshWhen;
  let when;
  if (whenCondition === "visible") {
    when = () => document.visibilityState === "visible";
  } else if (whenCondition === "focus") {
    when = () => document.hasFocus();
  }
  const onErrorStr = el.dataset.autoRefreshOnError;
  const onError = onErrorStr === "stop" ? "stop" : "retry";
  const cleanup = autoRefresh(partialName, {
    interval: interval,
    when: when,
    onError: onError
  });
  activeRefreshers.set(el, cleanup);
}

function cleanupElement(el) {
  const cleanup = activeRefreshers.get(el);
  if (cleanup) {
    cleanup();
    activeRefreshers.delete(el);
  }
}

function cleanupElementAndDescendants(el) {
  cleanupElement(el);
  const descendants = el.querySelectorAll("[data-auto-refresh]");
  descendants.forEach(cleanupElement);
}

function initAutoRefreshObserver() {
  const existingElements = document.querySelectorAll("[data-auto-refresh]");
  existingElements.forEach(processElement);
  function processAddedNode(node) {
    if (!(node instanceof HTMLElement)) {
      return;
    }
    if (node.hasAttribute("data-auto-refresh")) {
      processElement(node);
    }
    node.querySelectorAll("[data-auto-refresh]").forEach(processElement);
  }
  function processRemovedNode(node) {
    if (node instanceof HTMLElement) {
      cleanupElementAndDescendants(node);
    }
  }
  const observer = new MutationObserver(mutations => {
    for (const mutation of mutations) {
      mutation.addedNodes.forEach(processAddedNode);
      mutation.removedNodes.forEach(processRemovedNode);
    }
  });
  observer.observe(document.body, {
    childList: true,
    subtree: true
  });
}

function stopAllAutoRefreshers() {
  for (const cleanup of activeRefreshers.values()) {
    cleanup();
  }
  activeRefreshers.clear();
}

function getActiveRefresherCount() {
  return activeRefreshers.size;
}

const DEFAULT_MODULE_LOAD_WAIT_MS = 1e4;

function findFunctionInGlobal(name, exports) {
  const exportedFunction = exports[name];
  return typeof exportedFunction === "function" ? exportedFunction : void 0;
}

function findFunctionInScopes(name, scopes) {
  for (const scope of Object.values(scopes)) {
    const scopedFunction = scope[name];
    if (typeof scopedFunction === "function") {
      return scopedFunction;
    }
  }
  return void 0;
}

function collectExportedFunctionNames(global, scopes) {
  const fns = /* @__PURE__ */ new Set;
  for (const key of Object.keys(global)) {
    if (typeof global[key] === "function") {
      fns.add(key);
    }
  }
  for (const scope of Object.values(scopes)) {
    for (const key of Object.keys(scope)) {
      if (typeof scope[key] === "function") {
        fns.add(key);
      }
    }
  }
  return Array.from(fns);
}

function createModuleLoadTracker(waitMs) {
  let pending = 0;
  let settled;
  return {
    begin() {
      pending++;
    },
    finish() {
      pending--;
      if (pending > 0 || settled === void 0) {
        return;
      }
      settled.release();
    },
    whenSettled() {
      if (pending === 0) {
        return void 0;
      }
      if (settled === void 0) {
        let resolve;
        const promise = new Promise(settle => {
          resolve = settle;
        });
        const current = {
          promise: promise,
          release: () => void 0
        };
        const timer = setTimeout(() => current.release(), waitMs);
        current.release = () => {
          clearTimeout(timer);
          if (settled === current) {
            settled = void 0;
          }
          resolve();
        };
        settled = current;
      }
      return settled.promise;
    }
  };
}

function createPageContext(options = {}) {
  let globalExports = {};
  let scopedExports = {};
  let nameToIds = {};
  const moduleLoads = createModuleLoadTracker(options.moduleLoadWaitMs ?? DEFAULT_MODULE_LOAD_WAIT_MS);
  const ctx = {
    getFunction(name) {
      return findFunctionInGlobal(name, globalExports) ?? findFunctionInScopes(name, scopedExports);
    },
    hasFunction(name) {
      return typeof globalExports[name] === "function" || Object.values(scopedExports).some(scope => typeof scope[name] === "function");
    },
    getExportedFunctions() {
      return collectExportedFunctionNames(globalExports, scopedExports);
    },
    clear() {
      globalExports = {};
      scopedExports = {};
      nameToIds = {};
    },
    async loadModule(url, partialName) {
      const visit = _currentPageVisit();
      moduleLoads.begin();
      try {
        const module = await (import(url));
        if (_currentPageVisit() !== visit) {
          reportModuleFromEndedVisit(url);
          return;
        }
        if (partialName) {
          const partialId = module.__PARTIAL_ID__ ?? partialName;
          scopedExports[partialId] = {
            ...scopedExports[partialId] ?? {},
            ...module
          };
          ctx.registerPartialInstance(partialName, partialId);
        } else {
          globalExports = {
            ...globalExports,
            ...module
          };
        }
        if (typeof module.__reinit__ === "function") {
          module.__reinit__(visit);
        }
        options.onModuleLoaded?.(url, ctx.getExportedFunctions());
      } catch (error) {
        if (options.onError) {
          options.onError(error, `loadModule(${url})`);
        } else {
          console.error("[PageContext] Failed to load module:", {
            url: url,
            error: error
          });
        }
      } finally {
        moduleLoads.finish();
      }
    },
    setExports(newExports) {
      globalExports = {
        ...globalExports,
        ...newExports
      };
    },
    getScopedFunction(name, partialId) {
      const scope = scopedExports[partialId];
      return scope ? findFunctionInGlobal(name, scope) : void 0;
    },
    getFunctionsByPartialName(partialName, fnName) {
      return (nameToIds[partialName] ?? []).map(id => scopedExports[id]).filter(scope => Boolean(scope)).map(scope => scope[fnName]).filter(value => typeof value === "function");
    },
    registerPartialInstance(partialName, partialId) {
      nameToIds[partialName] ??= [];
      if (!nameToIds[partialName].includes(partialId)) {
        nameToIds[partialName].push(partialId);
      }
    },
    getRegisteredPartialNames() {
      return Object.keys(nameToIds);
    },
    whenModulesLoaded() {
      return moduleLoads.whenSettled();
    }
  };
  return ctx;
}

let globalPageContext = null;

function getGlobalPageContext() {
  globalPageContext ??= createPageContext();
  return globalPageContext;
}

function findClosestMatch(target, candidates, threshold = 3) {
  if (candidates.length === 0) {
    return void 0;
  }
  let bestMatch;
  let bestDistance = Infinity;
  for (const candidate of candidates) {
    const distance = levenshteinDistance(target.toLowerCase(), candidate.toLowerCase());
    if (distance < bestDistance && distance <= threshold) {
      bestDistance = distance;
      bestMatch = candidate;
    }
  }
  return bestMatch;
}

function levenshteinDistance(a, b) {
  if (a.length === 0) {
    return b.length;
  }
  if (b.length === 0) {
    return a.length;
  }
  const matrix = [];
  for (let i = 0; i <= b.length; i++) {
    matrix[i] = [ i ];
  }
  for (let j = 0; j <= a.length; j++) {
    matrix[0][j] = j;
  }
  for (let i = 1; i <= b.length; i++) {
    for (let j = 1; j <= a.length; j++) {
      if (b.charAt(i - 1) === a.charAt(j - 1)) {
        matrix[i][j] = matrix[i - 1][j - 1];
      } else {
        matrix[i][j] = Math.min(matrix[i - 1][j - 1] + 1, matrix[i][j - 1] + 1, matrix[i - 1][j] + 1);
      }
    }
  }
  return matrix[b.length][a.length];
}

function reportModuleFromEndedVisit(url) {
  console.debug("[PageContext] A module loaded after its page visit ended, so it was not started.", {
    url: url
  });
}

if (typeof window !== "undefined") {
  window.__pikoPageContext = getGlobalPageContext();
}

const HookEvent = {
  FRAMEWORK_READY: "framework:ready",
  PAGE_VIEW: "page:view",
  NAVIGATION_START: "navigation:start",
  NAVIGATION_COMPLETE: "navigation:complete",
  NAVIGATION_ERROR: "navigation:error",
  ACTION_START: "action:start",
  ACTION_COMPLETE: "action:complete",
  MODAL_OPEN: "modal:open",
  MODAL_CLOSE: "modal:close",
  PARTIAL_RENDER: "partial:render",
  FORM_DIRTY: "form:dirty",
  FORM_CLEAN: "form:clean",
  NETWORK_ONLINE: "network:online",
  NETWORK_OFFLINE: "network:offline",
  ERROR: "error",
  ANALYTICS_TRACK: "analytics:track",
  DIAGNOSTIC: "diagnostic"
};

function buildHooksAPI(registerHook, removeHook, clearHooks, getIsReady, hookEventRef) {
  return {
    on(event, callback, options) {
      return registerHook(event, callback, options);
    },
    once(event, callback, options) {
      return registerHook(event, callback, {
        ...options,
        once: true
      });
    },
    off(event, id) {
      removeHook(event, id);
    },
    clear(event) {
      clearHooks(event);
    },
    get ready() {
      return getIsReady();
    },
    events: hookEventRef
  };
}

function processHookQueue(registerHook) {
  const windowWithQueue = window;
  const queue = windowWithQueue.__PP_HOOKS_QUEUE__;
  if (!Array.isArray(queue)) {
    return;
  }
  for (const queued of queue) {
    registerHook(queued.event, queued.callback, queued.options);
  }
  windowWithQueue.__PP_HOOKS_QUEUE__ = [];
}

function createHookManager() {
  const hooks = /* @__PURE__ */ new Map;
  let isReady = false, hookIdCounter = 0;
  const generateId = () => `hook_${++hookIdCounter}`;
  const sortByPriority = (a, b) => b.priority - a.priority;
  const registerHook = (event, callback, options = {}) => {
    const id = options.id ?? generateId();
    const hook = {
      id: id,
      callback: callback,
      once: options.once ?? false,
      priority: options.priority ?? 0
    };
    const eventHooks = hooks.get(event) ?? [];
    if (!hooks.has(event)) {
      hooks.set(event, eventHooks);
    }
    eventHooks.push(hook);
    eventHooks.sort(sortByPriority);
    return () => removeHook(event, id);
  };
  const removeHook = (event, id) => {
    const eventHooks = hooks.get(event);
    if (!eventHooks) {
      return;
    }
    const index = eventHooks.findIndex(h => h.id === id);
    if (index !== -1) {
      eventHooks.splice(index, 1);
    }
  };
  const emit = (event, payload) => {
    const eventHooks = hooks.get(event);
    if (!eventHooks) {
      return;
    }
    const toRemove = [];
    for (const hook of eventHooks) {
      try {
        hook.callback(payload);
        if (hook.once) {
          toRemove.push(hook.id);
        }
      } catch (error) {
        console.error(`HookManager: Error in hook "${hook.id}" for event "${event}":`, error);
      }
    }
    for (const id of toRemove) {
      removeHook(event, id);
    }
  };
  const api = buildHooksAPI(registerHook, removeHook, event => {
    if (event) {
      hooks.delete(event);
    } else {
      hooks.clear();
    }
  }, () => isReady, HookEvent);
  return {
    api: api,
    emit: emit,
    processQueue() {
      processHookQueue(registerHook);
    },
    setReady() {
      isReady = true;
    }
  };
}

let _readyCallbacks = [];

let _isReady = false;

var piko;

(piko2 => {
  piko2.partial = partial;
  piko2.bus = bus;
  (nav2 => {
    nav2.navigate = navigate;
    nav2.back = goBack;
    nav2.forward = goForward;
    nav2.go = go;
    nav2.current = currentRoute;
    nav2.buildUrl = buildUrl;
    nav2.updateQuery = updateQuery;
    nav2.guard = registerNavigationGuard;
    nav2.matchPath = matchPath;
    nav2.extractParams = extractParams;
    function navigateTo(url, event2) {
      void PPFramework.navigateTo(url, event2);
    }
    nav2.navigateTo = navigateTo;
  })(piko2.nav || (piko2.nav = {}));
  (form2 => {
    form2.data = formData;
    form2.validate = validate;
    form2.reset = resetForm;
    form2.setValues = setFormValues;
  })(piko2.form || (piko2.form = {}));
  (ui2 => {
    ui2.loading = loading;
    ui2.withLoading = withLoading;
    ui2.withRetry = withRetry;
  })(piko2.ui || (piko2.ui = {}));
  (event2 => {
    event2.dispatch = dispatch;
    event2.listen = listen;
    event2.listenOnce = listenOnce;
    event2.waitFor = waitForEvent;
  })(piko2.event || (piko2.event = {}));
  (partials2 => {
    partials2.reload = reloadPartial;
    partials2.reloadGroup = reloadGroup;
    partials2.reloadCascade = reloadCascade;
    partials2.autoRefresh = autoRefresh;
    function render(options) {
      return PPFramework.remoteRender(options);
    }
    partials2.render = render;
  })(piko2.partials || (piko2.partials = {}));
  (sse2 => {
    sse2.subscribe = subscribeToUpdates;
    sse2.create = createSSESubscription;
  })(piko2.sse || (piko2.sse = {}));
  (timing2 => {
    timing2.debounce = debounce;
    timing2.throttle = throttle;
    timing2.debounceAsync = debounceAsync;
    timing2.throttleAsync = throttleAsync;
    timing2.timeout = timeout;
    timing2.poll = poll;
    timing2.nextFrame = nextFrame;
    timing2.waitFrames = waitFrames;
  })(piko2.timing || (piko2.timing = {}));
  (util2 => {
    util2.whenVisible = whenVisible;
    util2.withAbortSignal = withAbortSignal;
    util2.watchMutations = watchMutations;
    util2.whenIdle = whenIdle;
    util2.deferred = deferred;
    util2.once = once;
  })(piko2.util || (piko2.util = {}));
  (trace2 => {
    trace2.enable = trace.enable;
    trace2.disable = trace.disable;
    trace2.isEnabled = trace.isEnabled;
    trace2.clear = trace.clear;
    trace2.getEntries = trace.getEntries;
    trace2.getMetrics = trace.getMetrics;
    trace2.log = traceLog;
    function async(name, operation) {
      return traceAsync(name, operation)();
    }
    trace2.async = async;
  })(piko2.trace || (piko2.trace = {}));
  (autoRefreshObserver2 => {
    autoRefreshObserver2.init = initAutoRefreshObserver;
    autoRefreshObserver2.stopAll = stopAllAutoRefreshers;
    autoRefreshObserver2.getActiveCount = getActiveRefresherCount;
  })(piko2.autoRefreshObserver || (piko2.autoRefreshObserver = {}));
  (context2 => {
    context2.get = getGlobalPageContext;
  })(piko2.context || (piko2.context = {}));
  (hooks2 => {
    function on(hookEvent, callback, options) {
      return PPFramework.hooks.on(hookEvent, callback, options);
    }
    hooks2.on = on;
    function once2(hookEvent, callback, options) {
      return PPFramework.hooks.once(hookEvent, callback, options);
    }
    hooks2.once = once2;
    function off(hookEvent, id) {
      PPFramework.hooks.off(hookEvent, id);
    }
    hooks2.off = off;
    function clear(hookEvent) {
      PPFramework.hooks.clear(hookEvent);
    }
    hooks2.clear = clear;
    hooks2.events = HookEvent;
  })(piko2.hooks || (piko2.hooks = {}));
  (analytics2 => {
    function track(eventName, params) {
      PPFramework.emitHook(HookEvent.ANALYTICS_TRACK, {
        eventName: eventName,
        params: params ?? {},
        timestamp: Date.now()
      });
    }
    analytics2.track = track;
  })(piko2.analytics || (piko2.analytics = {}));
  function registerHelper(name, helper) {
    PPFramework.registerHelper(name, helper);
  }
  piko2.registerHelper = registerHelper;
  function getModuleConfig2(moduleName) {
    return PPFramework.getModuleConfig(moduleName);
  }
  piko2.getModuleConfig = getModuleConfig2;
  (loader2 => {
    function toggle(visible) {
      PPFramework.toggleLoader(visible);
    }
    loader2.toggle = toggle;
    function progress(percent) {
      PPFramework.updateProgressBar(percent);
    }
    loader2.progress = progress;
    function error(message) {
      PPFramework.displayError(message);
    }
    loader2.error = error;
    function create(color) {
      PPFramework.createLoaderIndicator(color);
    }
    loader2.create = create;
  })(piko2.loader || (piko2.loader = {}));
  (modal2 => {
    function open(options) {
      return PPFramework.openModalIfAvailable(options);
    }
    modal2.open = open;
  })(piko2.modal || (piko2.modal = {}));
  (network2 => {
    function isOnline() {
      return PPFramework.isOnline;
    }
    network2.isOnline = isOnline;
  })(piko2.network || (piko2.network = {}));
  function patchPartial(html, selector) {
    PPFramework.patchPartial(html, selector);
  }
  piko2.patchPartial = patchPartial;
  function ready(callback) {
    if (_isReady) {
      callback();
      return;
    }
    _readyCallbacks?.push(callback);
  }
  piko2.ready = ready;
  function _markReady() {
    _isReady = true;
    const callbacks = _readyCallbacks;
    _readyCallbacks = null;
    if (callbacks) {
      for (const callback of callbacks) {
        callback();
      }
    }
  }
  piko2._markReady = _markReady;
  (actions2 => {
    function dispatch2(actionName, element, domEvent) {
      PPFramework.dispatchAction(actionName, element, domEvent);
    }
    actions2.dispatch = dispatch2;
  })(piko2.actions || (piko2.actions = {}));
  (helpers2 => {
    function execute(domEvent, actionString, element) {
      PPFramework.executeHelper(domEvent, actionString, element);
    }
    helpers2.execute = execute;
  })(piko2.helpers || (piko2.helpers = {}));
  (assets2 => {
    function resolve(src, moduleName) {
      return PPFramework.assetSrc(src, moduleName);
    }
    assets2.resolve = resolve;
  })(piko2.assets || (piko2.assets = {}));
})(piko || (piko = {}));

if (typeof window !== "undefined") {
  window.piko = piko;
}

function findNearestPartialId(scope) {
  let current = scope;
  while (current) {
    const rawPartial = current.getAttribute("partial");
    const token = rawPartial?.trim().split(/\s+/)[0];
    if (token) {
      return token;
    }
    current = current.parentElement;
  }
  return void 0;
}

function createRefs(scope = document.body) {
  const partialId = findNearestPartialId(scope);
  const escapedPartialId = partialId ? escapeCSSAttrValue(partialId) : void 0;
  return new Proxy({}, {
    get(_, name) {
      if (typeof name !== "string" || name === "then") {
        return void 0;
      }
      const escapedName = escapeCSSAttrValue(name);
      let el;
      if (escapedPartialId) {
        el = document.querySelector(`[partial~="${escapedPartialId}"][p-ref="${escapedName}"]`);
      }
      el ??= scope.querySelector(`[p-ref="${escapedName}"]`);
      if (!el) {
        console.warn(`[pk] ref "${name}" not found in scope`);
        reportDiagnostic({
          kind: "ref-not-found",
          name: name,
          source: "pk.refs",
          context: partialId ?? void 0
        });
      }
      return el;
    }
  });
}

createRefs();

function _createPKContext(scope) {
  return {
    refs: createRefs(scope),
    createRefs: root => createRefs(root ?? scope),
    onConnected: callback => _addLifecycleCallback(scope, "onConnected", callback),
    onDisconnected: callback => _addLifecycleCallback(scope, "onDisconnected", callback),
    onBeforeRender: callback => _addLifecycleCallback(scope, "onBeforeRender", callback),
    onAfterRender: callback => _addLifecycleCallback(scope, "onAfterRender", callback),
    onUpdated: callback => _addLifecycleCallback(scope, "onUpdated", callback),
    onCleanup: cleanupFunction => onCleanup(cleanupFunction, scope)
  };
}

function _createPagePKContext(scope, visit) {
  const lifecycle = _createPageLifecycle(scope, visit);
  return {
    refs: createRefs(scope),
    createRefs: root => createRefs(root ?? scope),
    onConnected: callback => lifecycle.add("onConnected", callback),
    onDisconnected: callback => lifecycle.add("onDisconnected", callback),
    onBeforeRender: callback => lifecycle.add("onBeforeRender", callback),
    onAfterRender: callback => lifecycle.add("onAfterRender", callback),
    onUpdated: callback => lifecycle.add("onUpdated", callback),
    onCleanup: cleanupFunction => lifecycle.addCleanup(cleanupFunction)
  };
}

const BLOCK_DELIMITER = "\n\n";

const DEFAULT_EVENT_TYPE = "message";

const COMPLETE_EVENT_TYPE = "complete";

const ERROR_EVENT_TYPE = "error";

const EVENT_LINE_PREFIX = "event: ";

const DATA_LINE_PREFIX = "data: ";

const ID_LINE_PREFIX = "id: ";

function parseSSEBlock(block) {
  const trimmed = block.trim();
  if (!trimmed || trimmed.startsWith(":")) {
    return null;
  }
  let eventType = "";
  let rawData = "";
  let id;
  for (const line of trimmed.split("\n")) {
    if (line.startsWith(EVENT_LINE_PREFIX)) {
      eventType = line.substring(EVENT_LINE_PREFIX.length);
    } else if (line.startsWith(DATA_LINE_PREFIX)) {
      rawData = line.substring(DATA_LINE_PREFIX.length);
    } else if (line.startsWith(ID_LINE_PREFIX)) {
      id = line.substring(ID_LINE_PREFIX.length);
    }
  }
  if (!eventType && !rawData) {
    return null;
  }
  if (!eventType) {
    eventType = DEFAULT_EVENT_TYPE;
  }
  let data = rawData;
  try {
    data = JSON.parse(rawData);
  } catch {}
  return {
    eventType: eventType,
    data: data,
    id: id
  };
}

function processSSEBlock(block, callbacks) {
  const parsed = parseSSEBlock(block);
  if (!parsed) {
    return null;
  }
  if (parsed.eventType === COMPLETE_EVENT_TYPE) {
    return {
      completeData: parsed.data
    };
  }
  if (parsed.eventType === ERROR_EVENT_TYPE) {
    const errorData = parsed.data;
    const message = typeof errorData?.message === "string" ? errorData.message : "SSE stream error";
    throw createActionError(0, message, void 0, parsed.data);
  }
  callbacks.onEvent(parsed.data, parsed.eventType);
  if (parsed.id && callbacks.onEventId) {
    callbacks.onEventId(parsed.id);
  }
  return null;
}

async function consumeSSEStream(reader, callbacks) {
  const decoder = new TextDecoder;
  let buffer = "";
  let completeData = void 0;
  let receivedComplete = false;
  for (;;) {
    const {done: done, value: value} = await reader.read();
    if (done) {
      break;
    }
    buffer += decoder.decode(value, {
      stream: true
    });
    const parts = buffer.split(BLOCK_DELIMITER);
    buffer = parts.pop() ?? "";
    for (const part of parts) {
      const result = processSSEBlock(part, callbacks);
      if (!result) {
        continue;
      }
      completeData = result.completeData;
      receivedComplete = true;
    }
  }
  return {
    completeData: completeData,
    receivedComplete: receivedComplete
  };
}

async function readSSEStream(body, callbacks, _signal) {
  const reader = body.getReader();
  try {
    const {completeData: completeData, receivedComplete: receivedComplete} = await consumeSSEStream(reader, callbacks);
    if (!receivedComplete) {
      throw createActionError(0, "SSE stream ended without completion");
    }
    return completeData;
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") {
      throw createActionError(0, "Request cancelled");
    }
    if (error !== null && typeof error === "object" && "status" in error) {
      throw error;
    }
    const message = error instanceof Error ? error.message : "SSE connection lost";
    throw createActionError(0, message);
  } finally {
    try {
      reader.releaseLock();
    } catch {}
  }
}

const CSRF_TOKEN_META_NAME = "csrf-token";

const CSRF_EPHEMERAL_META_NAME = "csrf-ephemeral";

function getCSRFTokenFromMeta() {
  return document.querySelector(`meta[name="${CSRF_TOKEN_META_NAME}"]`)?.content ?? null;
}

function getCSRFEphemeralFromMeta() {
  return document.querySelector(`meta[name="${CSRF_EPHEMERAL_META_NAME}"]`)?.content ?? null;
}

function getCSRFTokensFromMeta() {
  return {
    actionToken: getCSRFTokenFromMeta(),
    ephemeralToken: getCSRFEphemeralFromMeta()
  };
}

const ALLOW_REPEAT_ATTR = "pk-allow-repeat";

const ARIA_BUSY_ATTR = "aria-busy";

const DEFAULT_GUARD_HOLD_MS = 6e4;

class ActionRepeatGuard {
  constructor() {
    this.inFlight = /* @__PURE__ */ new WeakMap;
    this.busyMarks = /* @__PURE__ */ new WeakMap;
  }
  async run(send, run) {
    if (allowsRepeat(send)) {
      return run();
    }
    if (this.isInFlight(send.element, send.actionName)) {
      return;
    }
    const release = this.acquire(send);
    try {
      await run();
    } finally {
      release();
    }
  }
  isInFlight(element, actionName) {
    return this.inFlight.get(element)?.has(actionName) ?? false;
  }
  acquire(send) {
    const token = {};
    let actions = this.inFlight.get(send.element);
    if (!actions) {
      actions = /* @__PURE__ */ new Map;
      this.inFlight.set(send.element, actions);
    }
    actions.set(send.actionName, token);
    const busyElements = busyElementsOf(send);
    busyElements.forEach(element => this.markBusy(element));
    let released = false;
    const release = () => {
      if (released) {
        return;
      }
      released = true;
      clearTimeout(timer);
      this.dropToken(send.element, send.actionName, token);
      busyElements.forEach(element => this.unmarkBusy(element));
    };
    const timer = setTimeout(release, send.holdMilliseconds);
    return release;
  }
  dropToken(element, actionName, token) {
    const actions = this.inFlight.get(element);
    if (actions?.get(actionName) !== token) {
      return;
    }
    actions.delete(actionName);
    if (actions.size === 0) {
      this.inFlight.delete(element);
    }
  }
  markBusy(element) {
    const mark = this.busyMarks.get(element);
    if (mark) {
      mark.holds++;
      return;
    }
    const addedAttribute = !element.hasAttribute(ARIA_BUSY_ATTR);
    if (addedAttribute) {
      element.setAttribute(ARIA_BUSY_ATTR, "true");
    }
    this.busyMarks.set(element, {
      holds: 1,
      addedAttribute: addedAttribute
    });
  }
  unmarkBusy(element) {
    const mark = this.busyMarks.get(element);
    if (!mark) {
      return;
    }
    mark.holds--;
    if (mark.holds > 0) {
      return;
    }
    this.busyMarks.delete(element);
    if (mark.addedAttribute) {
      element.removeAttribute(ARIA_BUSY_ATTR);
    }
  }
}

const helperSubmitTriggers = /* @__PURE__ */ new WeakMap;

function requestSubmitFrom(form, trigger) {
  const ownerDocument = form.ownerDocument;
  const recordTrigger = event => {
    if (event.target === form) {
      helperSubmitTriggers.set(event, trigger);
    }
  };
  ownerDocument.addEventListener("submit", recordTrigger, {
    capture: true
  });
  try {
    form.requestSubmit();
  } finally {
    ownerDocument.removeEventListener("submit", recordTrigger, {
      capture: true
    });
  }
}

function guardHoldMilliseconds(timeoutMilliseconds) {
  return Math.max(DEFAULT_GUARD_HOLD_MS, timeoutMilliseconds ?? 0);
}

function submitTriggerOf(event) {
  if (event?.type !== "submit") {
    return null;
  }
  const submitter = event.submitter;
  if (submitter instanceof HTMLElement) {
    return submitter;
  }
  return helperSubmitTriggers.get(event) ?? null;
}

function busyElementsOf(send) {
  const trigger = submitTriggerOf(send.event);
  if (trigger && trigger !== send.element) {
    return [ send.element, trigger ];
  }
  return [ send.element ];
}

function allowsRepeat(send) {
  const candidates = [ send.element, submitTriggerOf(send.event), send.element.closest("form") ];
  return candidates.some(candidate => candidate?.hasAttribute(ALLOW_REPEAT_ATTR) === true);
}

const DEFAULT_CAPTCHA_TOKEN_FIELD = "_captcha_token";

const CAPTCHA_FIELD_MARKER = "_captcha_field";

const DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS = 1e4;

const MAX_TIMER_DELAY_MS = 2147483647;

function findCaptchaToken(args) {
  if (args.length !== 1 || typeof args[0] !== "object" || args[0] === null || args[0] instanceof FormData) {
    return null;
  }
  const data = args[0];
  const marker = data[CAPTCHA_FIELD_MARKER];
  const field = typeof marker === "string" && marker !== "" ? marker : DEFAULT_CAPTCHA_TOKEN_FIELD;
  const token = data[field];
  if (typeof token !== "string" || token === "") {
    return null;
  }
  return {
    data: data,
    field: field,
    token: token
  };
}

function captchaRefreshTimeout() {
  const configured = window.__pikoCaptchaRefreshTimeout;
  if (typeof configured === "number" && Number.isFinite(configured) && configured > 0) {
    return Math.min(configured, MAX_TIMER_DELAY_MS);
  }
  return DEFAULT_CAPTCHA_REFRESH_TIMEOUT_MS;
}

function raceRefresher(refresher, located, actionName, timeoutMilliseconds, signal) {
  return new Promise((resolve, reject) => {
    const finish = () => {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onAbort);
    };
    const onAbort = () => {
      finish();
      resolve({
        status: "aborted"
      });
    };
    const timer = setTimeout(() => {
      finish();
      resolve({
        status: "expired"
      });
    }, timeoutMilliseconds);
    signal?.addEventListener("abort", onAbort, {
      once: true
    });
    const settle = async () => {
      try {
        const token = await refresher(located.token, actionName);
        finish();
        resolve({
          status: "settled",
          token: token
        });
      } catch (error) {
        finish();
        reject(error instanceof Error ? error : new Error(String(error)));
      }
    };
    void settle();
  });
}

function refreshCaptchaToken(actionName, args, signal) {
  const refreshers = typeof window === "undefined" ? void 0 : window.__pikoCaptchaRefreshers;
  if (!Array.isArray(refreshers) || refreshers.length === 0) {
    return args;
  }
  const located = findCaptchaToken(args);
  if (!located) {
    return args;
  }
  return replaceCaptchaToken(refreshers, actionName, args, located, signal);
}

async function replaceCaptchaToken(refreshers, actionName, args, located, signal) {
  const timeoutMilliseconds = captchaRefreshTimeout();
  for (const refresher of refreshers) {
    if (signal?.aborted) {
      return args;
    }
    let outcome;
    try {
      outcome = await raceRefresher(refresher, located, actionName, timeoutMilliseconds, signal);
    } catch (error) {
      console.warn("[piko] Captcha token refresh failed, sending the existing token.", error);
      continue;
    }
    if (outcome.status === "aborted") {
      return args;
    }
    if (outcome.status === "expired") {
      console.warn(`[piko] Captcha token refresh took longer than ${timeoutMilliseconds}ms, sending the existing token.`);
      return args;
    }
    if (typeof outcome.token === "string" && outcome.token !== "") {
      return [ {
        ...located.data,
        [located.field]: outcome.token
      } ];
    }
  }
  return args;
}

function sendWithCaptchaToken(actionName, args, signal, send) {
  const prepared = refreshCaptchaToken(actionName, args, signal);
  if (Array.isArray(prepared)) {
    return send(prepared);
  }
  return prepared.then(preparedArgs => {
    signal?.throwIfAborted();
    return send(preparedArgs);
  });
}

const MAX_QUERY_ARGUMENTS = 1e3;

const MAX_QUERY_URL_LENGTH = 8192;

const MAX_QUERY_ARGUMENT_DEPTH = 32;

const CSRF_EPHEMERAL_TOKEN_KEY = "_csrf_ephemeral_token";

const UNQUOTABLE_KEY_PATTERN = /['\\]/u;

class ActionQueryEncodingError extends Error {
  constructor(message) {
    super(message);
    this.name = "ActionQueryEncodingError";
  }
}

function appendParameter(encoding, key, value) {
  if (key !== CSRF_EPHEMERAL_TOKEN_KEY) {
    encoding.count++;
  }
  if (encoding.count > MAX_QUERY_ARGUMENTS) {
    throw new ActionQueryEncodingError(`Action "${encoding.actionName}" has more than ${MAX_QUERY_ARGUMENTS} argument values, which is the most a GET or HEAD request can carry. Use POST for this action.`);
  }
  encoding.params.append(key, value);
}

function memberPath(encoding, prefix, key) {
  if (UNQUOTABLE_KEY_PATTERN.test(key)) {
    throw new ActionQueryEncodingError(`Action "${encoding.actionName}" has an argument key containing a quote or backslash under "${prefix}", which a GET or HEAD request cannot carry. Use POST for this action.`);
  }
  return `${prefix}['${key}']`;
}

function leafText(value) {
  switch (typeof value) {
   case "string":
    return value;

   case "number":
    return Number.isFinite(value) ? String(value) : null;

   case "boolean":
   case "bigint":
    return String(value);

   default:
    return null;
  }
}

function rejectBodyOnlyValue(encoding, path, value) {
  if (value instanceof Blob || value instanceof FormData) {
    throw new ActionQueryEncodingError(`Action "${encoding.actionName}" has a file or form data argument at "${path}", which a GET or HEAD request cannot carry. Use POST for this action.`);
  }
}

function encodeValue(encoding, path, value, depth) {
  if (value === null || value === void 0) {
    return;
  }
  rejectBodyOnlyValue(encoding, path, value);
  if (typeof value !== "object") {
    const text = leafText(value);
    if (text !== null) {
      appendParameter(encoding, path, text);
    }
    return;
  }
  if (depth >= MAX_QUERY_ARGUMENT_DEPTH) {
    throw new ActionQueryEncodingError(`Action "${encoding.actionName}" has arguments nested more than ${MAX_QUERY_ARGUMENT_DEPTH} levels deep at "${path}". Flatten the arguments or use POST for this action.`);
  }
  const serialisable = value;
  if (typeof serialisable.toJSON === "function") {
    encodeValue(encoding, path, serialisable.toJSON(), depth + 1);
    return;
  }
  if (Array.isArray(value)) {
    value.forEach((item, index) => encodeValue(encoding, `${path}[${index}]`, item, depth + 1));
    return;
  }
  for (const [key, child] of Object.entries(value)) {
    encodeValue(encoding, memberPath(encoding, path, key), child, depth + 1);
  }
}

function rejectNestedPositionalArgs(actionName, args) {
  if (args.length === 1 && typeof args[0] === "object" && args[0] !== null) {
    return;
  }
  const nestedIndex = args.findIndex(arg => typeof arg === "object" && arg !== null && typeof arg.toJSON !== "function");
  if (nestedIndex !== -1) {
    throw new ActionQueryEncodingError(`Action "${actionName}" takes several arguments and argument ${nestedIndex} is an object or list, which a GET or HEAD request cannot bind. Pass a single input object or use POST for this action.`);
  }
}

function marshalActionArgs(args) {
  if (args.length === 0) {
    return {};
  }
  if (args.length === 1 && typeof args[0] === "object" && args[0] !== null) {
    return {
      ...args[0]
    };
  }
  return {
    args: Object.fromEntries(args.map((value, index) => [ String(index), value ]))
  };
}

function buildQueryURL(actionName, url, args, ephemeralToken) {
  const encoding = {
    params: new URLSearchParams,
    count: 0,
    actionName: actionName
  };
  args.forEach((arg, index) => rejectBodyOnlyValue(encoding, `argument ${index}`, arg));
  rejectNestedPositionalArgs(actionName, args);
  const queryArgs = marshalActionArgs(args);
  if (ephemeralToken) {
    queryArgs[CSRF_EPHEMERAL_TOKEN_KEY] = ephemeralToken;
  }
  for (const [key, value] of Object.entries(queryArgs)) {
    encodeValue(encoding, key, value, 0);
  }
  const query = encoding.params.toString();
  const fullURL = query === "" ? url : url + (url.includes("?") ? "&" : "?") + query;
  if (fullURL.length > MAX_QUERY_URL_LENGTH) {
    throw new ActionQueryEncodingError(`Action "${actionName}" needs a ${fullURL.length} character URL to send its arguments, more than the ${MAX_QUERY_URL_LENGTH} a GET or HEAD request may use. Use POST for this action.`);
  }
  return fullURL;
}

const HTTP_STATUS_UNPROCESSABLE$1 = 422;

const HTTP_STATUS_BAD_REQUEST = 400;

const HTTP_STATUS_NO_CONTENT = 204;

const INVALID_ARGUMENTS_CODE = "invalid_arguments";

const HTTP_STATUS_FORBIDDEN$1 = 403;

const CSRF_ERROR_EXPIRED = "csrf_expired";

const CSRF_ERROR_INVALID = "csrf_invalid";

const DEFAULT_RETRY_BASE_DELAY = 1e3;

const MAX_RETRY_DELAY = 3e4;

const DEFAULT_SSE_RECONNECT_DELAY = 3e3;

const MAX_SSE_RECONNECT_DELAY = 3e4;

const HTTP_STATUS_TIMEOUT = 408;

const HTTP_STATUS_TOO_EARLY = 425;

const HTTP_STATUS_TOO_MANY_REQUESTS = 429;

const HTTP_STATUS_SERVER_ERROR = 500;

const HTTP_STATUS_BAD_GATEWAY = 502;

const HTTP_STATUS_SERVICE_UNAVAILABLE = 503;

const HTTP_STATUS_GATEWAY_TIMEOUT = 504;

const HTTP_STATUS_OK = 200;

const DEFAULT_SSE_RETRYABLE_STATUSES = [ HTTP_STATUS_TIMEOUT, HTTP_STATUS_TOO_EARLY, HTTP_STATUS_TOO_MANY_REQUESTS, HTTP_STATUS_SERVER_ERROR, HTTP_STATUS_BAD_GATEWAY, HTTP_STATUS_SERVICE_UNAVAILABLE, HTTP_STATUS_GATEWAY_TIMEOUT ];

const RANDOM_STRING_RADIX = 36;

const RANDOM_STRING_SLICE_START = 2;

const RANDOM_STRING_SLICE_END = 9;

const debounceTimers = /* @__PURE__ */ new Map;

const repeatGuard = new ActionRepeatGuard;

function getCSRFTokens(element) {
  const actionToken = element?.getAttribute("data-csrf-action-token") ?? getCSRFTokenFromMeta();
  const ephemeralToken = element?.getAttribute("data-csrf-ephemeral-token") ?? getCSRFEphemeralFromMeta();
  return {
    actionToken: actionToken,
    ephemeralToken: ephemeralToken
  };
}

function isCSRFError(status, responseData) {
  return status === HTTP_STATUS_FORBIDDEN$1 && (responseData.error === CSRF_ERROR_EXPIRED || responseData.error === CSRF_ERROR_INVALID);
}

function attemptCSRFRecovery(responseData, element, retryAction) {
  if (responseData.error === CSRF_ERROR_INVALID) {
    window.location.reload();
    return true;
  }
  const partial2 = element.closest("[partial_src]");
  if (partial2) {
    partial2.dispatchEvent(new CustomEvent("refresh-partial", {
      bubbles: false,
      detail: {
        afterMorph: () => {
          const refreshedEl = partial2.querySelector("[data-csrf-action-token]");
          if (refreshedEl) {
            retryAction();
          } else {
            console.error("[ActionExecutor] Could not find element with CSRF token after partial refresh");
          }
        }
      }
    }));
    return true;
  }
  window.location.reload();
  return true;
}

function validateForm(element, event) {
  const form = element.closest("form");
  if (!form) {
    return true;
  }
  if (form.noValidate) {
    return true;
  }
  const submitter = event?.submitter;
  if (submitter?.formNoValidate) {
    return true;
  }
  return form.reportValidity();
}

function clearPreviousErrors(form) {
  form.querySelectorAll("[error]").forEach(el => {
    el.removeAttribute("error");
  });
}

function applyServerErrors(form, errors) {
  clearPreviousErrors(form);
  for (const [fieldName, messages] of Object.entries(errors)) {
    const errorMessage = Array.isArray(messages) ? messages.join(", ") : String(messages);
    const fields = form.querySelectorAll(`[name="${fieldName}"]`);
    if (fields.length > 0) {
      fields.forEach(field => {
        field.setAttribute("error", errorMessage);
      });
    }
  }
}

function showLoading(target, element) {
  if (target === true) {
    applyLoadingIndicator(element);
  } else if (typeof target === "string") {
    const el = document.querySelector(target);
    if (el) {
      applyLoadingIndicator(el);
    }
  } else if (target instanceof HTMLElement) {
    applyLoadingIndicator(target);
  }
}

function hideLoading(target, element) {
  if (target === true) {
    removeLoadingIndicator(element);
  } else if (typeof target === "string") {
    const el = document.querySelector(target);
    if (el) {
      removeLoadingIndicator(el);
    }
  } else if (target instanceof HTMLElement) {
    removeLoadingIndicator(target);
  }
}

function calculateRetryDelay(attempt, config) {
  const backoff = config.backoff ?? "exponential";
  if (backoff === "linear") {
    return Math.min(DEFAULT_RETRY_BASE_DELAY * (attempt + 1), MAX_RETRY_DELAY);
  }
  return Math.min(DEFAULT_RETRY_BASE_DELAY * Math.pow(2, attempt), MAX_RETRY_DELAY);
}

function delay(ms) {
  return new Promise(resolve => setTimeout(resolve, ms));
}

async function executeWithRetry(actionName, args, method, actionToken, ephemeralToken, retryConfig, options) {
  const maxAttempts = retryConfig?.attempts ?? 1;
  let lastError = null;
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    try {
      return await executeServerAction(actionName, args, method, actionToken, ephemeralToken, options);
    } catch (error) {
      if (error instanceof Error && !("status" in error)) {
        lastError = createActionError(0, error.message);
      } else {
        lastError = error;
      }
      const isTimeout = lastError.status === HTTP_STATUS_TIMEOUT;
      const isCancelled = lastError.status === 0 && lastError.message === "Request cancelled";
      const isRetryable = (lastError.status === 0 || lastError.status >= HTTP_STATUS_SERVER_ERROR || isTimeout) && !isCancelled;
      if (!isRetryable || attempt >= maxAttempts - 1) {
        throw lastError;
      }
      const retryDelay = calculateRetryDelay(attempt, retryConfig ?? {});
      await delay(retryDelay);
    }
  }
  throw lastError;
}

function buildActionBody(args, ephemeralToken) {
  const headers = {};
  const bodyData = marshalActionArgs(args);
  if (ephemeralToken) {
    bodyData["_csrf_ephemeral_token"] = ephemeralToken;
  }
  const hasFiles = Object.values(bodyData).some(v => v instanceof File || v instanceof Blob);
  if (hasFiles) {
    const formData2 = new FormData;
    for (const [key, value] of Object.entries(bodyData)) {
      if (value instanceof File) {
        formData2.append(key, value, value.name);
      } else if (value instanceof Blob) {
        formData2.append(key, value);
      } else if (value !== void 0 && value !== null) {
        formData2.append(key, String(value));
      }
    }
    return {
      body: formData2,
      headers: headers
    };
  }
  headers["Content-Type"] = "application/json";
  return {
    body: JSON.stringify(bodyData),
    headers: headers
  };
}

const BODILESS_METHODS = /* @__PURE__ */ new Set([ "GET", "HEAD" ]);

function methodCarriesBody(method) {
  return !BODILESS_METHODS.has(method.toUpperCase());
}

function buildActionRequest(actionName, args, method, ephemeralToken) {
  const url = `/_piko/actions/${actionName}`;
  if (methodCarriesBody(method)) {
    return {
      url: url,
      ...buildActionBody(args, ephemeralToken)
    };
  }
  return {
    url: buildQueryURL(actionName, url, args, ephemeralToken),
    body: void 0,
    headers: {}
  };
}

function createRequestAbortController(options) {
  const controller = new AbortController;
  let timeoutId;
  if (options?.signal) {
    if (options.signal.aborted) {
      controller.abort();
    } else {
      options.signal.addEventListener("abort", () => controller.abort());
    }
  }
  if (options?.timeout && options.timeout > 0) {
    timeoutId = setTimeout(() => controller.abort(), options.timeout);
  }
  return {
    controller: controller,
    timeoutId: timeoutId
  };
}

function responseHasNoBody(response, method) {
  return method.toUpperCase() === "HEAD" || response.status === HTTP_STATUS_NO_CONTENT;
}

function failedResponseError(status, responseData) {
  return createActionError(status, responseData.message ?? responseData.error ?? `Action failed with status ${status}`, status === HTTP_STATUS_UNPROCESSABLE$1 ? responseData.errors : void 0, responseData.error ?? responseData.code ?? responseData.data, responseData._helpers);
}

async function parseActionResponse(response, method) {
  if (responseHasNoBody(response, method)) {
    if (!response.ok) {
      throw failedResponseError(response.status, {});
    }
    return {
      status: response.status
    };
  }
  let responseData;
  try {
    responseData = await response.json();
  } catch {
    throw createActionError(response.status, "Failed to parse server response", void 0, void 0);
  }
  if (!response.ok) {
    throw failedResponseError(response.status, responseData);
  }
  return responseData;
}

function isAbortError$1(error) {
  return typeof error === "object" && error !== null && error.name === "AbortError";
}

function rethrowAsActionError(error, options) {
  if (isAbortError$1(error)) {
    const isTimeout = options?.timeout && !options.signal?.aborted;
    throw createActionError(isTimeout ? HTTP_STATUS_TIMEOUT : 0, isTimeout ? "Request timeout" : "Request cancelled");
  }
  if (error instanceof ActionQueryEncodingError) {
    throw createActionError(HTTP_STATUS_BAD_REQUEST, error.message, void 0, INVALID_ARGUMENTS_CODE);
  }
  if (error instanceof TypeError) {
    throw createActionError(0, error.message);
  }
  throw error;
}

async function executeServerAction(actionName, args, method, actionToken, ephemeralToken, options) {
  const {controller: controller, timeoutId: timeoutId} = createRequestAbortController(options);
  const actionSpan = debugSpan("action.request", actionName);
  try {
    return await sendWithCaptchaToken(actionName, args, controller.signal, async preparedArgs => {
      const {url: url, body: body, headers: headers} = buildActionRequest(actionName, preparedArgs, method, ephemeralToken);
      if (actionToken) {
        headers["X-CSRF-Action-Token"] = actionToken;
      }
      const response = await fetch(url, {
        method: method,
        headers: debugRequest(url, headers),
        credentials: "same-origin",
        body: body,
        signal: controller.signal
      });
      runtimeVersionGate.observe(response.headers);
      return parseActionResponse(response, method);
    });
  } catch (error) {
    if (isAbortError$1(error) || error instanceof ActionQueryEncodingError) {
      return rethrowAsActionError(error, options);
    }
    throw error;
  } finally {
    actionSpan?.();
    if (timeoutId) {
      clearTimeout(timeoutId);
    }
  }
}

function getDebounceKey(actionName, element) {
  element.dataset.ppActionId ??= `action-${Date.now()}-${Math.random().toString(RANDOM_STRING_RADIX).slice(RANDOM_STRING_SLICE_START, RANDOM_STRING_SLICE_END)}`;
  return `${actionName}:${element.dataset.ppActionId}`;
}

function clearDebounce(key) {
  const timer = debounceTimers.get(key);
  if (timer) {
    clearTimeout(timer);
    debounceTimers.delete(key);
  }
}

async function executeHelpers(helpers, element, event) {
  const helperRegistry = getGlobalHelperRegistry();
  const errors = [];
  for (const helper of helpers) {
    try {
      const args = (helper.args ?? []).map(a => String(a));
      await helperRegistry.execute(helper.name, element, event, args);
    } catch (error) {
      console.error(`[ActionExecutor] Helper "${helper.name}" failed:`, error);
      errors.push(error);
    }
  }
  if (errors.length > 0) {
    throw new AggregateError(errors, `${errors.length} helper(s) failed`);
  }
}

async function invokeSuccessCallback(descriptor, response, element, event) {
  if (!descriptor.onSuccess) {
    return;
  }
  try {
    const data = response.data ?? response;
    const next = descriptor.onSuccess(data);
    if (isActionDescriptor(next)) {
      await scheduleAction(next, element, event, executeAction);
    }
  } catch (error) {
    console.error("[ActionExecutor] onSuccess callback failed:", error);
    throw error;
  }
}

function validateAndEmitStart(descriptor, element, form, actionStartTime, event) {
  if (form) {
    clearPreviousErrors(form);
    if (!validateForm(element, event)) {
      return false;
    }
  }
  return true;
}

async function executeServerRequest(descriptor, element) {
  const {actionToken: actionToken, ephemeralToken: ephemeralToken} = getCSRFTokens(element);
  if (descriptor.onProgress) {
    const sseOptions = {
      timeout: descriptor.timeout,
      signal: descriptor.signal
    };
    let data;
    if (descriptor.retryStream) {
      data = await executeServerActionSSEWithRetry({
        actionName: descriptor.action,
        args: descriptor.args ?? [],
        method: descriptor.method ?? "POST",
        actionToken: actionToken,
        ephemeralToken: ephemeralToken,
        onProgress: descriptor.onProgress,
        retryConfig: descriptor.retryStream,
        options: sseOptions,
        refreshTokens: () => getCSRFTokens(element)
      });
    } else {
      data = await executeServerActionSSE({
        actionName: descriptor.action,
        args: descriptor.args ?? [],
        method: descriptor.method ?? "POST",
        actionToken: actionToken,
        ephemeralToken: ephemeralToken,
        onProgress: descriptor.onProgress,
        options: sseOptions
      });
    }
    return {
      data: data,
      status: HTTP_STATUS_OK
    };
  }
  return await executeWithRetry(descriptor.action, descriptor.args ?? [], descriptor.method ?? "POST", actionToken, ephemeralToken, descriptor.retry, {
    timeout: descriptor.timeout,
    signal: descriptor.signal
  });
}

async function handleActionSuccess(descriptor, response, element, event, form, actionStartTime) {
  const context = debugContext();
  if (!descriptor.shouldSuppressHelpers && response._helpers && response._helpers.length > 0) {
    await executeHelpers(response._helpers, element, event);
  }
  await debugRun(context, () => invokeSuccessCallback(descriptor, response, element, event));
}

function invokeErrorHandlers(actionError, descriptor, rawError) {
  if (descriptor.onError) {
    try {
      descriptor.onError(actionError);
    } catch (callbackError) {
      console.error("[ActionExecutor] onError callback failed:", callbackError);
    }
  } else {
    console.error("[ActionExecutor] Action failed:", rawError);
  }
}

async function handleActionFailure(descriptor, error, element, event, form, actionStartTime) {
  const context = debugContext();
  const actionError = error;
  const errorCode = typeof actionError.data === "string" ? actionError.data : void 0;
  if (isCSRFError(actionError.status, {
    error: errorCode
  })) {
    const recovered = attemptCSRFRecovery({
      error: errorCode
    }, element, () => {
      void executeAction(descriptor, element, event);
    });
    if (recovered) {
      return true;
    }
  }
  if (actionError._helpers && actionError._helpers.length > 0) {
    await executeHelpers(actionError._helpers, element, event);
  }
  if (actionError.status === HTTP_STATUS_UNPROCESSABLE$1 && actionError.validationErrors && form) {
    applyServerErrors(form, actionError.validationErrors);
  }
  debugRun(context, () => invokeErrorHandlers(actionError, descriptor, error));
  return false;
}

async function executeAction(descriptor, element, event) {
  const context = debugContext();
  const actionStartTime = Date.now();
  const form = element.closest("form");
  if (!validateAndEmitStart(descriptor, element, form, actionStartTime, event)) {
    return;
  }
  if (descriptor.optimistic) {
    try {
      descriptor.optimistic();
    } catch (error) {
      console.error("[ActionExecutor] Optimistic update failed:", error);
    }
  }
  if (descriptor.loading !== void 0) {
    showLoading(descriptor.loading, element);
  }
  try {
    const response = await executeServerRequest(descriptor, element);
    await debugRun(context, () => handleActionSuccess(descriptor, response, element, event, form, actionStartTime));
  } catch (error) {
    const recovered = await debugRun(context, () => handleActionFailure(descriptor, error, element, event, form));
    if (recovered) {
      return;
    }
    throw error;
  } finally {
    const onComplete = descriptor.onComplete;
    if (onComplete) {
      try {
        debugRun(context, () => onComplete.call(descriptor));
      } catch (error) {
        console.error("[ActionExecutor] onComplete callback failed:", error);
      }
    }
    if (descriptor.loading !== void 0) {
      hideLoading(descriptor.loading, element);
    }
  }
}

function executeGuardedAction(descriptor, element, event) {
  return repeatGuard.run({
    actionName: descriptor.action,
    element: element,
    event: event,
    holdMilliseconds: guardHoldMilliseconds(descriptor.timeout)
  }, () => executeAction(descriptor, element, event));
}

function scheduleAction(descriptor, element, event, runner) {
  if (!descriptor.debounce || descriptor.debounce <= 0) {
    return runner(descriptor, element, event);
  }
  const debounceKey = getDebounceKey(descriptor.action, element);
  clearDebounce(debounceKey);
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      debounceTimers.delete(debounceKey);
      runner(descriptor, element, event).then(resolve).catch(err => {
        console.error("[ActionExecutor] Debounced action failed:", err);
        reject(err instanceof Error ? err : new Error(String(err)));
      });
    }, descriptor.debounce);
    debounceTimers.set(debounceKey, timer);
  });
}

async function handleAction(descriptor, element, event) {
  return scheduleAction(descriptor, element, event, executeGuardedAction);
}

const SSE_CONTENT_TYPE = "text/event-stream";

const SSE_ACCEPT_HEADER = "text/event-stream";

function calculateSSEReconnectDelay(attempt, config) {
  const baseDelay = config.baseDelay ?? DEFAULT_SSE_RECONNECT_DELAY;
  const maxDelay = config.maxDelay ?? MAX_SSE_RECONNECT_DELAY;
  const backoff = config.backoff ?? "linear";
  if (backoff === "linear") {
    return Math.min(baseDelay * (attempt + 1), maxDelay);
  }
  return Math.min(baseDelay * Math.pow(2, attempt), maxDelay);
}

function buildSSEHeaders(actionToken, ephemeralToken, lastEventId) {
  const headers = {
    "Content-Type": "application/json",
    Accept: SSE_ACCEPT_HEADER
  };
  if (actionToken && ephemeralToken) {
    headers["X-CSRF-Action-Token"] = actionToken;
  }
  if (lastEventId) {
    headers["Last-Event-ID"] = lastEventId;
  }
  return headers;
}

function buildSSEUrl(actionName, actionToken, ephemeralToken) {
  let url = `/_piko/actions/${actionName}`;
  if (actionToken && ephemeralToken) {
    url += `?_csrf_ephemeral_token=${encodeURIComponent(ephemeralToken)}`;
  }
  return url;
}

async function readErrorBody(response, method) {
  if (responseHasNoBody(response, method)) {
    return {};
  }
  try {
    return await response.json();
  } catch {
    return {};
  }
}

function buildSSERequest(actionName, args, method, actionToken, ephemeralToken) {
  if (methodCarriesBody(method)) {
    return {
      url: buildSSEUrl(actionName, actionToken, ephemeralToken),
      body: JSON.stringify(marshalActionArgs(args))
    };
  }
  const queryToken = actionToken ? ephemeralToken : null;
  return {
    url: buildQueryURL(actionName, `/_piko/actions/${actionName}`, args, queryToken),
    body: void 0
  };
}

async function readSSEResponse(response, method, handlers, signal) {
  if (!response.ok) {
    throw failedResponseError(response.status, await readErrorBody(response, method));
  }
  if (responseHasNoBody(response, method)) {
    return void 0;
  }
  const contentType = response.headers.get("Content-Type") ?? "";
  if (contentType.startsWith(SSE_CONTENT_TYPE) && response.body) {
    return readSSEStream(response.body, handlers);
  }
  try {
    return await response.json();
  } catch {
    throw createActionError(response.status, "Failed to parse server response");
  }
}

async function executeServerActionSSEInternal(params) {
  const {actionName: actionName, args: args, method: method, actionToken: actionToken, ephemeralToken: ephemeralToken, onProgress: onProgress, options: options, lastEventId: lastEventId, onEventId: onEventId} = params;
  debugBind(onProgress);
  onEventId ? debugBind(onEventId) : void 0;
  const headers = buildSSEHeaders(actionToken, ephemeralToken, lastEventId);
  const {controller: controller, timeoutId: timeoutId} = createRequestAbortController(options);
  try {
    return await sendWithCaptchaToken(actionName, args, controller.signal, async preparedArgs => {
      params.onArgumentsPrepared?.(preparedArgs);
      const {url: url, body: body} = buildSSERequest(actionName, preparedArgs, method, actionToken, ephemeralToken);
      const response = await fetch(url, {
        method: method,
        headers: debugRequest(url, headers),
        credentials: "same-origin",
        body: body,
        signal: controller.signal
      });
      runtimeVersionGate.observe(response.headers);
      return readSSEResponse(response, method, {
        onEvent: onProgress,
        onEventId: onEventId
      }, controller.signal);
    });
  } catch (error) {
    return rethrowAsActionError(error, options);
  } finally {
    if (timeoutId) {
      clearTimeout(timeoutId);
    }
  }
}

async function executeServerActionSSE(params) {
  return executeServerActionSSEInternal(params);
}

function isSSECSRFError(error) {
  return error.status === HTTP_STATUS_FORBIDDEN$1 && (error.data === CSRF_ERROR_EXPIRED || error.data === CSRF_ERROR_INVALID);
}

function isReconnectableSSEError(error, retryableStatuses) {
  if (error.message === "Request cancelled") {
    return false;
  }
  if (isSSECSRFError(error)) {
    return true;
  }
  if (retryableStatuses.includes(error.status)) {
    return true;
  }
  if (error.data !== void 0) {
    return false;
  }
  return error.status === 0;
}

function nextReconnectTokens(tokens, params) {
  const {retryConfig: retryConfig, refreshTokens: refreshTokens} = params;
  if (retryConfig.refreshTokensOnReconnect === false || !refreshTokens) {
    return tokens;
  }
  const refreshed = refreshTokens();
  return {
    actionToken: refreshed.actionToken ?? tokens.actionToken,
    ephemeralToken: refreshed.ephemeralToken ?? tokens.ephemeralToken
  };
}

async function handleSSEStreamError(error, reconnectCount, tokens, params) {
  const {retryConfig: retryConfig, options: options} = params;
  const retryableStatuses = retryConfig.retryableStatuses ?? DEFAULT_SSE_RETRYABLE_STATUSES;
  if (!isReconnectableSSEError(error, retryableStatuses)) {
    retryConfig.onError?.(error, false);
    throw error;
  }
  if (reconnectCount >= retryConfig.maxReconnects) {
    retryConfig.onError?.(error, false);
    throw createActionError(error.status, `SSE stream failed after ${reconnectCount} reconnection attempts`);
  }
  retryConfig.onError?.(error, true);
  retryConfig.onDisconnect?.();
  await delay(calculateSSEReconnectDelay(reconnectCount, retryConfig));
  if (options?.signal?.aborted) {
    throw createActionError(0, "Request cancelled");
  }
  return nextReconnectTokens(tokens, params);
}

async function executeServerActionSSEWithRetry(params) {
  const {actionName: actionName, method: method, onProgress: onProgress, retryConfig: retryConfig, options: options} = params;
  let tokens = {
    actionToken: params.actionToken,
    ephemeralToken: params.ephemeralToken
  };
  let args = params.args;
  let reconnectCount = 0;
  let lastEventId;
  for (;;) {
    try {
      let isReconnection = reconnectCount > 0;
      const wrappedOnProgress = (data, eventType) => {
        if (isReconnection) {
          reconnectCount = 0;
          isReconnection = false;
        }
        onProgress(data, eventType);
      };
      return await executeServerActionSSEInternal({
        actionName: actionName,
        args: args,
        method: method,
        actionToken: tokens.actionToken,
        ephemeralToken: tokens.ephemeralToken,
        onProgress: wrappedOnProgress,
        options: options,
        lastEventId: lastEventId,
        onEventId: id => {
          lastEventId = id;
        },
        onArgumentsPrepared: prepared => {
          args = prepared;
        }
      });
    } catch (error) {
      tokens = await handleSSEStreamError(error, reconnectCount, tokens, params);
      reconnectCount++;
      retryConfig.onReconnect?.(reconnectCount);
    }
  }
}

async function callServerActionDirect(actionName, args, method = "POST", options) {
  const {actionToken: actionToken, ephemeralToken: ephemeralToken} = getCSRFTokens();
  if (options?.onProgress) {
    let data;
    const sseOptions = {
      timeout: options.timeout,
      signal: options.signal
    };
    if (options.retryStream) {
      data = await executeServerActionSSEWithRetry({
        actionName: actionName,
        args: args,
        method: method,
        actionToken: actionToken,
        ephemeralToken: ephemeralToken,
        onProgress: options.onProgress,
        retryConfig: options.retryStream,
        options: sseOptions,
        refreshTokens: () => getCSRFTokens()
      });
    } else {
      data = await executeServerActionSSE({
        actionName: actionName,
        args: args,
        method: method,
        actionToken: actionToken,
        ephemeralToken: ephemeralToken,
        onProgress: options.onProgress,
        options: sseOptions
      });
    }
    return {
      data: data,
      status: HTTP_STATUS_OK,
      message: void 0,
      helpers: void 0
    };
  }
  const response = await executeServerAction(actionName, args, method, actionToken, ephemeralToken, options);
  const helpers = response._helpers;
  if (!options?.suppressHelpers && helpers && helpers.length > 0) {
    await executeHelpers(helpers, document.body);
  }
  return {
    data: response.data ?? response,
    status: response.status ?? HTTP_STATUS_OK,
    message: response.message,
    helpers: helpers
  };
}

const HTTP_STATUS_UNPROCESSABLE = 422;

const HTTP_STATUS_UNAUTHORIZED = 401;

const HTTP_STATUS_FORBIDDEN = 403;

function createActionError(status, message, validationErrors, data, helpers) {
  return {
    status: status,
    message: message,
    validationErrors: validationErrors,
    data: data,
    _helpers: helpers,
    get isNetworkError() {
      return this.status === 0;
    },
    get isValidationError() {
      return this.status === HTTP_STATUS_UNPROCESSABLE && this.validationErrors !== void 0;
    },
    get isAuthError() {
      return this.status === HTTP_STATUS_UNAUTHORIZED || this.status === HTTP_STATUS_FORBIDDEN;
    }
  };
}

function isActionDescriptor(value) {
  return value !== null && typeof value === "object" && typeof value.action === "string";
}

class ActionBuilder {
  constructor(actionName, args) {
    this._suppressHelpers = false;
    this._action = actionName;
    this._args = args;
  }
  get action() {
    return this._action;
  }
  get args() {
    return this._args;
  }
  get method() {
    return this._method;
  }
  get optimistic() {
    return this._optimistic;
  }
  get onSuccess() {
    return this._onSuccess;
  }
  get onError() {
    return this._onError;
  }
  get onComplete() {
    return this._onComplete;
  }
  get loading() {
    return this._loading;
  }
  get debounce() {
    return this._debounce;
  }
  get retry() {
    return this._retry;
  }
  get timeout() {
    return this._timeout;
  }
  get signal() {
    return this._signal;
  }
  get shouldSuppressHelpers() {
    return this._suppressHelpers;
  }
  get onProgress() {
    return this._onProgress;
  }
  get retryStream() {
    return this._retryStream;
  }
  setMethod(method) {
    this._method = method;
    return this;
  }
  setOptimistic(optimisticUpdate) {
    this._optimistic = optimisticUpdate;
    return this;
  }
  setOnSuccess(successHandler) {
    this._onSuccess = successHandler;
    return this;
  }
  setOnError(errorHandler) {
    this._onError = errorHandler;
    return this;
  }
  setOnComplete(completeHandler) {
    this._onComplete = completeHandler;
    return this;
  }
  setLoading(target) {
    this._loading = target;
    return this;
  }
  setDebounce(ms) {
    this._debounce = ms;
    return this;
  }
  setRetry(attempts, backoff) {
    this._retry = {
      attempts: attempts,
      backoff: backoff
    };
    return this;
  }
  setTimeout(ms) {
    this._timeout = ms;
    return this;
  }
  setSignal(signal) {
    this._signal = signal;
    return this;
  }
  setOnProgress(progressHandler) {
    this._onProgress = progressHandler;
    return this;
  }
  setRetryStream(config) {
    this._retryStream = config;
    return this;
  }
  withMethod(method) {
    return this.setMethod(method);
  }
  withOptimistic(optimisticUpdate) {
    return this.setOptimistic(optimisticUpdate);
  }
  withOnSuccess(successHandler) {
    return this.setOnSuccess(successHandler);
  }
  withOnError(errorHandler) {
    return this.setOnError(errorHandler);
  }
  withOnComplete(completeHandler) {
    return this.setOnComplete(completeHandler);
  }
  withLoading(target) {
    return this.setLoading(target);
  }
  withDebounce(ms) {
    return this.setDebounce(ms);
  }
  withRetry(attempts, backoff) {
    return this.setRetry(attempts, backoff);
  }
  withTimeout(ms) {
    return this.setTimeout(ms);
  }
  withSignal(signal) {
    return this.setSignal(signal);
  }
  withOnProgress(progressHandler) {
    return this.setOnProgress(progressHandler);
  }
  withRetryStream(config) {
    return this.setRetryStream(config);
  }
  suppressHelpers() {
    this._suppressHelpers = true;
    return this;
  }
  build() {
    return {
      action: this._action,
      args: this._args,
      method: this._method,
      optimistic: this._optimistic,
      onSuccess: this._onSuccess,
      onError: this._onError,
      onComplete: this._onComplete,
      loading: this._loading,
      debounce: this._debounce,
      retry: this._retry,
      timeout: this._timeout,
      signal: this._signal,
      shouldSuppressHelpers: this._suppressHelpers || void 0,
      onProgress: this._onProgress,
      retryStream: this._retryStream
    };
  }
  async call() {
    const response = await callServerActionDirect(this._action, this._args, this._method ?? "POST", {
      timeout: this._timeout,
      signal: this._signal,
      suppressHelpers: this._suppressHelpers || void 0,
      onProgress: this._onProgress,
      retryStream: this._retryStream
    });
    return response.data;
  }
}

function createActionBuilder(name, args) {
  if (typeof args.toObject === "function") {
    args = args.toObject();
  }
  return new ActionBuilder(name, [ args ]);
}

const actionFunctionRegistry = /* @__PURE__ */ new Map;

function registerActionFunction(name, actionFactory) {
  actionFunctionRegistry.set(name, actionFactory);
}

function getActionFunction(name) {
  return actionFunctionRegistry.get(name);
}

async function batch(...actions) {
  return batchWith({}, ...actions);
}

async function batchWith(options, ...actions) {
  const {actionToken: actionToken, ephemeralToken: ephemeralToken} = getCSRFTokensFromMeta();
  const headers = {
    "Content-Type": "application/json"
  };
  if (actionToken) {
    headers["X-CSRF-Action-Token"] = actionToken;
  }
  const body = {
    actions: actions.map(a => ({
      name: a.action,
      args: marshalActionArgs(a.args ?? [])
    }))
  };
  if (ephemeralToken) {
    body["_csrf_ephemeral_token"] = ephemeralToken;
  }
  if (options.parallel) {
    body["parallel"] = true;
  }
  const response = await fetch("/_piko/actions/_batch", {
    method: "POST",
    headers: headers,
    credentials: "same-origin",
    body: JSON.stringify(body)
  });
  runtimeVersionGate.observe(response.headers);
  if (!response.ok) {
    throw createActionError(response.status, `Batch request failed with status ${response.status}`);
  }
  return response.json();
}

const LOADER_FADE_MS = 300;

const PROGRESS_MIN = 0;

const PROGRESS_MAX$1 = 100;

const TRICKLE_TICK_MS = 250;

const TRICKLE_STEP = .1;

const TRICKLE_TTFB_TARGET = 50;

const TRICKLE_DOWNLOAD_TARGET = 90;

const TRICKLE_EPSILON = .5;

const trickleTargetFor = phase => phase === "trickle1" ? TRICKLE_TTFB_TARGET : TRICKLE_DOWNLOAD_TARGET;

function paintBar(el, percent) {
  el.style.display = "block";
  el.style.width = `${percent}%`;
}

function clearTrickleTimer(state) {
  if (state.trickleTimer !== null) {
    clearInterval(state.trickleTimer);
    state.trickleTimer = null;
  }
}

function clearFadeTimer(state) {
  if (state.fadeTimer !== null) {
    clearTimeout(state.fadeTimer);
    state.fadeTimer = null;
  }
}

function advanceTrickle(state, el) {
  const target = trickleTargetFor(state.phase);
  if (state.displayPercent >= target - TRICKLE_EPSILON) {
    return;
  }
  state.displayPercent += (target - state.displayPercent) * TRICKLE_STEP;
  if (state.displayPercent > target - TRICKLE_EPSILON) {
    state.displayPercent = target - TRICKLE_EPSILON;
  }
  paintBar(el, state.displayPercent);
}

function startTrickle(state, el, enabled, tickMs) {
  clearTrickleTimer(state);
  if (!enabled) {
    return;
  }
  state.trickleTimer = setInterval(() => advanceTrickle(state, el), tickMs);
}

function buildLoaderEl(colour) {
  const el = document.createElement("div");
  el.id = "ppf-loader-bar";
  el.style.cssText = [ "position:fixed", "top:0", "left:0", "width:0%", "height:2px", `background:${colour}`, "transition:width .2s", "z-index:9999", "pointer-events:none", "display:none" ].join(";");
  return el;
}

function clampPercent(percent) {
  if (percent < PROGRESS_MIN) {
    return PROGRESS_MIN;
  }
  if (percent > PROGRESS_MAX$1) {
    return PROGRESS_MAX$1;
  }
  return percent;
}

function createLoaderUI(options = {}) {
  const {colour: colour = "#29e", fadeMs: fadeMs = LOADER_FADE_MS, container: container = document.body, trickle: trickle = true, trickleTickMs: trickleTickMs = TRICKLE_TICK_MS} = options;
  const el = buildLoaderEl(colour);
  container.appendChild(el);
  const state = {
    phase: "idle",
    displayPercent: 0,
    trickleTimer: null,
    fadeTimer: null
  };
  return {
    show() {
      clearFadeTimer(state);
      state.phase = "trickle1";
      state.displayPercent = 0;
      paintBar(el, state.displayPercent);
      startTrickle(state, el, trickle, trickleTickMs);
    },
    hide() {
      clearTrickleTimer(state);
      state.phase = "finishing";
      state.displayPercent = PROGRESS_MAX$1;
      paintBar(el, state.displayPercent);
      clearFadeTimer(state);
      state.fadeTimer = setTimeout(() => {
        el.style.width = "0%";
        el.style.display = "none";
        state.displayPercent = 0;
        state.phase = "idle";
        state.fadeTimer = null;
      }, fadeMs);
    },
    setProgress(percent) {
      const pct = clampPercent(percent);
      clearTrickleTimer(state);
      if (pct > state.displayPercent) {
        state.displayPercent = pct;
      }
      paintBar(el, state.displayPercent);
    },
    headersReceived() {
      if (state.phase !== "trickle1") {
        return;
      }
      state.phase = "trickle2";
      if (state.displayPercent < TRICKLE_TTFB_TARGET) {
        state.displayPercent = TRICKLE_TTFB_TARGET;
      }
      paintBar(el, state.displayPercent);
      startTrickle(state, el, trickle, trickleTickMs);
    },
    destroy() {
      clearTrickleTimer(state);
      clearFadeTimer(state);
      el.remove();
    }
  };
}

const ERROR_DISPLAY_MS = 5e3;

function createErrorDisplay(options = {}) {
  const {displayMs: displayMs = ERROR_DISPLAY_MS, container: container = document.body} = options;
  let currentElement = null;
  let timeoutId = null;
  return {
    show(message) {
      const existingEl = document.getElementById("ppf-error-message");
      if (existingEl) {
        existingEl.textContent = message;
        return;
      }
      if (timeoutId) {
        clearTimeout(timeoutId);
      }
      const errEl = document.createElement("div");
      errEl.id = "ppf-error-message";
      errEl.style.cssText = [ "position:fixed", "top:60px", "left:50%", "transform:translateX(-50%)", "background:#f44336", "color:#fff", "padding:6px 12px", "border-radius:4px", "font-family:sans-serif", "z-index:99999" ].join(";");
      errEl.textContent = message;
      container.appendChild(errEl);
      currentElement = errEl;
      timeoutId = setTimeout(() => {
        if (errEl.parentNode) {
          errEl.parentNode.removeChild(errEl);
        }
        currentElement = null;
        timeoutId = null;
      }, displayMs);
    },
    clear() {
      if (timeoutId) {
        clearTimeout(timeoutId);
        timeoutId = null;
      }
      if (currentElement?.parentNode) {
        currentElement.parentNode.removeChild(currentElement);
        currentElement = null;
      }
    }
  };
}

function createHelperRegistry() {
  const registry = /* @__PURE__ */ new Map;
  return {
    register(name, helper) {
      if (registry.has(name)) {
        console.warn(`HelperRegistry: Overwriting already registered helper "${name}".`);
      }
      registry.set(name, helper);
    },
    get(name) {
      return registry.get(name);
    },
    async execute(name, element, event, args) {
      const helper = registry.get(name);
      if (helper) {
        await helper(element, event, ...args);
      } else {
        console.warn(`HelperRegistry: Unknown helper "${name}"`);
      }
    },
    has(name) {
      return registry.has(name);
    }
  };
}

const SVG_NAMESPACE = "http://www.w3.org/2000/svg";

function applyHiddenSpriteStyle(sheet) {
  sheet.style.position = "absolute";
  sheet.style.width = "0";
  sheet.style.height = "0";
  sheet.style.overflow = "hidden";
}

function findChildById(parent, id) {
  return Array.from(parent.children).find(child => child.id === id);
}

function mergeById(target, source) {
  Array.from(source.children).forEach(child => {
    const id = child.id;
    if (id) {
      const existing = findChildById(target, id);
      if (existing) {
        existing.replaceWith(child.cloneNode(true));
      } else {
        target.appendChild(child.cloneNode(true));
      }
      return;
    }
    const alreadyPresent = Array.from(target.children).some(existing => !existing.id && existing.isEqualNode(child));
    if (!alreadyPresent) {
      target.appendChild(child.cloneNode(true));
    }
  });
}

function mergeDefinitions(mainSheet, newSheet) {
  const newDefs = newSheet.querySelector(":scope > defs");
  if (!newDefs) {
    return;
  }
  let mainDefs = mainSheet.querySelector(":scope > defs");
  if (!mainDefs) {
    mainDefs = document.createElementNS(SVG_NAMESPACE, "defs");
    mainSheet.insertBefore(mainDefs, mainSheet.firstChild);
  }
  mergeById(mainDefs, newDefs);
}

function createSpriteSheetManager() {
  return {
    merge(newSheet) {
      if (!newSheet) {
        return;
      }
      const mainSheet = document.getElementById("sprite");
      if (!mainSheet) {
        console.warn("SpriteSheetManager: Main sprite sheet with id='sprite' not found. Cannot merge new sprites.");
        newSheet.id = "sprite";
        applyHiddenSpriteStyle(newSheet);
        document.body.appendChild(newSheet);
        return;
      }
      mergeDefinitions(mainSheet, newSheet);
      const newSymbols = newSheet.querySelectorAll("symbol");
      newSymbols.forEach(newSymbol => {
        const symbolId = newSymbol.id;
        if (!symbolId) {
          console.warn("SpriteSheetManager: Found a symbol without an ID, skipping.", newSymbol);
          return;
        }
        const existingSymbol = findChildById(mainSheet, symbolId);
        if (existingSymbol) {
          existingSymbol.replaceWith(newSymbol.cloneNode(true));
        } else {
          mainSheet.appendChild(newSymbol.cloneNode(true));
        }
      });
    },
    ensureExists() {
      if (!document.getElementById("sprite")) {
        const sheet = document.createElementNS(SVG_NAMESPACE, "svg");
        sheet.id = "sprite";
        applyHiddenSpriteStyle(sheet);
        document.body.appendChild(sheet);
      }
    }
  };
}

function createModuleLoader() {
  const loadedModuleScripts = /* @__PURE__ */ new Set;
  function loadScript(src) {
    if (loadedModuleScripts.has(src)) {
      return void 0;
    }
    loadedModuleScripts.add(src);
    const newScript = document.createElement("script");
    newScript.type = "module";
    newScript.src = src;
    const loaded = new Promise(resolve => {
      newScript.addEventListener("load", () => resolve(), {
        once: true
      });
      newScript.addEventListener("error", () => resolve(), {
        once: true
      });
    });
    document.body.appendChild(applyPageCSPToken(newScript));
    return loaded;
  }
  return {
    loadFromDocument(doc2) {
      const loads = [];
      const moduleScripts = doc2.querySelectorAll('script[type="module"]');
      moduleScripts.forEach(scriptElement => {
        const src = scriptElement.getAttribute("src");
        const loaded = src ? loadScript(src) : void 0;
        if (loaded) {
          loads.push(loaded);
        }
      });
      if (loads.length === 0) {
        return void 0;
      }
      return Promise.all(loads).then(() => void 0);
    },
    async loadFromDocumentAsync(doc2) {
      const loadPromises = [];
      let failCount = 0;
      const moduleScripts = doc2.querySelectorAll('script[type="module"]');
      moduleScripts.forEach(scriptEl => {
        const src = scriptEl.getAttribute("src");
        if (src && !loadedModuleScripts.has(src)) {
          loadedModuleScripts.add(src);
          loadPromises.push(import(src).catch(err => {
            failCount++;
            console.error(`ModuleLoader: Failed to load module ${src}:`, err);
          }));
        }
      });
      await Promise.all(loadPromises);
      if (failCount > 0) {
        console.error(`ModuleLoader: ${failCount}/${loadPromises.length} module(s) failed to load`);
      }
    },
    hasLoaded(src) {
      return loadedModuleScripts.has(src);
    },
    getLoadedModules() {
      return loadedModuleScripts;
    }
  };
}

function initModuleLoaderFromPage(loader) {
  const initialScripts = document.querySelectorAll('script[type="module"]');
  const loadedModules = loader.getLoadedModules();
  initialScripts.forEach(scriptEl => {
    const src = scriptEl.getAttribute("src");
    if (src) {
      loadedModules.add(src);
    }
  });
}

function createLinkHeaderParser() {
  return {
    parseAndApply(linkHeader) {
      if (!linkHeader) {
        return;
      }
      const links = linkHeader.split(/,\s*/);
      links.forEach(link => {
        const parts = link.split(";");
        const urlMatch = parts[0].trim().match(/<(.+)>/);
        if (!urlMatch) {
          return;
        }
        const url = urlMatch[1];
        const params = {};
        for (let i = 1; i < parts.length; i++) {
          const paramParts = parts[i].trim().split("=");
          const key = paramParts[0];
          params[key] = paramParts[1] ? paramParts[1].replace(/"/g, "") : "true";
        }
        if (document.querySelector(`link[href="${url}"]`)) {
          return;
        }
        const linkEl = document.createElement("link");
        linkEl.href = url;
        if (params.rel) {
          linkEl.rel = params.rel;
        }
        if (params.as) {
          linkEl.setAttribute("as", params.as);
        }
        if ("crossorigin" in params) {
          linkEl.crossOrigin = params.crossorigin === "true" ? "" : params.crossorigin;
        }
        if (params.type) {
          linkEl.type = params.type;
        }
        document.head.appendChild(applyPageCSPToken(linkEl));
      });
    }
  };
}

const BASE64_BLOCK_SIZE = 4;

function resolveArgsWithEvent(args, event, element) {
  return args.map(a => {
    if (a.t === "e") {
      return event;
    }
    if (a.t === "f") {
      if (!element) {
        console.warn("[DOMBinder] $form used but no element context available");
        return null;
      }
      const form = element.closest("form");
      if (!form) {
        console.warn("[DOMBinder] $form used but no form ancestor found for element:", element);
        return null;
      }
      return formData(form);
    }
    return a.v;
  });
}

function resolveArgsForAction(args, event, element) {
  return args.map(a => {
    if (a.t === "e") {
      return event;
    }
    if (a.t === "f") {
      if (!element) {
        console.warn("[DOMBinder] $form used but no element context available");
        return {};
      }
      const form = element.closest("form");
      if (!form) {
        console.warn("[DOMBinder] $form used but no form ancestor found for element:", element);
        return {};
      }
      return formData(form).toObject();
    }
    return a.v;
  });
}

const BOUND_MARKER = "pk-ev-bound";

function getAttrTrimmed(el, attr) {
  return el.getAttribute(attr)?.trim() ?? "";
}

const P_MODAL_PARAM_PREFIX = "p-modal-param:";

const P_ON_PREFIX_LEN = 5;

const P_EVENT_PREFIX_LEN = 8;

const NATIVE_URI_SCHEMES = [ "tel:", "mailto:", "sms:", "geo:", "webcal:", "facetime:", "facetime-audio:", "skype:", "whatsapp:", "viber:", "maps:", "comgooglemaps:" ];

const BLOCKED_URI_SCHEMES = [ "javascript:", "data:", "blob:", "file:" ];

function isNativeScheme(href) {
  const lowerHref = href.toLowerCase();
  return NATIVE_URI_SCHEMES.some(scheme => lowerHref.startsWith(scheme));
}

function isBlockedScheme(href) {
  const lowerHref = href.toLowerCase();
  return BLOCKED_URI_SCHEMES.some(scheme => lowerHref.startsWith(scheme));
}

function findPartialScopes(el) {
  let current = el;
  while (current) {
    const partialAttr = current.getAttribute("partial")?.trim();
    if (partialAttr) {
      return partialAttr.split(/\s+/);
    }
    current = current.parentElement;
  }
  return [];
}

function parseFunctionReference(ref) {
  if (ref.startsWith("@")) {
    const dotIndex = ref.indexOf(".");
    if (dotIndex > 1) {
      return {
        partialName: ref.slice(1, dotIndex),
        fnName: ref.slice(dotIndex + 1)
      };
    }
  }
  return {
    partialName: null,
    fnName: ref
  };
}

function collectModalParams(el) {
  const params = /* @__PURE__ */ new Map;
  for (const {name: name, value: value} of Array.from(el.attributes)) {
    if (name.startsWith(P_MODAL_PARAM_PREFIX)) {
      const paramName = name.slice(P_MODAL_PARAM_PREFIX.length).trim();
      params.set(paramName, value.trim());
    }
  }
  return params;
}

function deferUntilModulesLoaded(ctx) {
  if (ctx.awaitedModules === true || ctx.event.cancelable) {
    return false;
  }
  const modulesLoaded = getGlobalPageContext().whenModulesLoaded();
  if (modulesLoaded === void 0) {
    return false;
  }
  void modulesLoaded.then(() => {
    dispatchHandler({
      ...ctx,
      awaitedModules: true
    });
  });
  return true;
}

function executeHelper(helper, ctx) {
  const args = ctx.resolvedArgs.map(a => {
    if (a.t === "e") {
      return ctx.event.type;
    }
    if (a.t === "f") {
      const form = ctx.el.closest("form");
      if (!form) {
        return "";
      }
      return formData(form).toJSON();
    }
    return String(a.v);
  });
  try {
    const result = helper(ctx.el, ctx.event, ...args);
    if (result instanceof Promise) {
      result.catch(err => {
        console.error("[DOMBinder] Async helper execution failed:", err);
      });
    }
  } catch (err) {
    console.error("[DOMBinder] Helper execution failed:", err);
  }
}

function dispatchIfActionDescriptor(result, el, event, errorPrefix, fnName) {
  if (isActionDescriptor(result)) {
    handleAction(result, el, event).catch(err => {
      console.error(`${errorPrefix} Action execution failed for "${fnName}":`, err);
    });
    return;
  }
  if (result instanceof Promise) {
    result.then(resolved => {
      if (isActionDescriptor(resolved)) {
        return handleAction(resolved, el, event);
      }
      return void 0;
    }).catch(err => {
      console.error(`${errorPrefix} Async action execution failed for "${fnName}":`, err);
    });
  }
}

function executePageFunction(pageFunction, fnName, ctx, errorPrefix) {
  if (!pageFunction) {
    return;
  }
  try {
    const args = resolveArgsWithEvent(ctx.resolvedArgs, ctx.event, ctx.el);
    const result = pageFunction(ctx.event, ...args);
    dispatchIfActionDescriptor(result, ctx.el, ctx.event, errorPrefix, fnName);
  } catch (error) {
    console.error(`${errorPrefix} Error in page handler "${fnName}":`, error);
  }
}

function executeRegisteredAction(actionFunction, fnName, ctx, errorPrefix) {
  try {
    const args = resolveArgsForAction(ctx.resolvedArgs, ctx.event, ctx.el);
    const result = actionFunction(...args);
    dispatchIfActionDescriptor(result, ctx.el, ctx.event, errorPrefix, fnName);
  } catch (error) {
    console.error(`${errorPrefix} Error in action handler "${fnName}":`, error);
  }
}

function handleCustomEventNoModifier(ctx) {
  const pageContext = getGlobalPageContext();
  if (pageContext.hasFunction(ctx.payload.f)) {
    executePageFunction(pageContext.getFunction(ctx.payload.f), ctx.payload.f, ctx, "[DOMBinder]");
    return;
  }
  const helper = ctx.helperRegistry.get(ctx.payload.f);
  if (helper) {
    executeHelper(helper, ctx);
    return;
  }
  const actionFn = getActionFunction(ctx.payload.f);
  if (actionFn) {
    executeRegisteredAction(actionFn, ctx.payload.f, ctx, "[DOMBinder]");
    return;
  }
  if (deferUntilModulesLoaded(ctx)) {
    return;
  }
  const available = pageContext.getExportedFunctions();
  const suggestion = findClosestMatch(ctx.payload.f, available);
  reportDiagnostic({
    kind: "handler-not-found",
    name: ctx.payload.f,
    source: "p-event"
  });
  let message = `[DOMBinder] Function "${ctx.payload.f}" not found for p-event handler.`;
  message += ` Did you forget to export it?`;
  if (suggestion) {
    message += ` Did you mean "${suggestion}"?`;
  }
  if (available.length > 0) {
    message += ` Available functions: ${available.join(", ")}`;
  }
  console.warn(message);
}

function executeSinglePartialFunction(partialFunction, ctx, args, errorLabel) {
  try {
    const result = partialFunction(ctx.event, ...args);
    dispatchIfActionDescriptor(result, ctx.el, ctx.event, "[DOMBinder]", errorLabel);
  } catch (error) {
    console.error(`[DOMBinder] Error in ${errorLabel}:`, error);
  }
}

function handleExplicitPartialCall(ctx, explicitPartial, fnName) {
  const pageContext = getGlobalPageContext();
  const fns = pageContext.getFunctionsByPartialName(explicitPartial, fnName);
  if (fns.length > 0) {
    const args = resolveArgsWithEvent(ctx.resolvedArgs, ctx.event, ctx.el);
    const errorLabel = `@${explicitPartial}.${fnName}`;
    fns.forEach(partialFunction => executeSinglePartialFunction(partialFunction, ctx, args, errorLabel));
    return;
  }
  if (deferUntilModulesLoaded(ctx)) {
    return;
  }
  const available = pageContext.getRegisteredPartialNames();
  const suggestion = findClosestMatch(explicitPartial, available);
  reportDiagnostic({
    kind: "handler-not-found",
    name: `@${explicitPartial}.${fnName}`,
    source: "p-on"
  });
  let message = `[DOMBinder] Partial "${explicitPartial}" not found or has no function "${fnName}".`;
  if (suggestion) {
    message += ` Did you mean "@${suggestion}"?`;
  }
  if (available.length > 0) {
    message += ` Registered partials: ${available.join(", ")}`;
  }
  console.warn(message);
}

function handleImplicitScopeCall(ctx, fnName) {
  const pageContext = getGlobalPageContext();
  const partialScopes = findPartialScopes(ctx.el);
  let pageFunction;
  for (const scopeToken of partialScopes) {
    pageFunction = pageContext.getScopedFunction(fnName, scopeToken);
    if (pageFunction) {
      break;
    }
  }
  pageFunction ??= pageContext.getFunction(fnName);
  if (pageFunction) {
    executePageFunction(pageFunction, fnName, ctx, "[DOMBinder]");
    return;
  }
  const helper = ctx.helperRegistry.get(fnName);
  if (helper) {
    executeHelper(helper, ctx);
    return;
  }
  const actionFn = getActionFunction(fnName);
  if (actionFn) {
    executeRegisteredAction(actionFn, fnName, ctx, "[DOMBinder]");
    return;
  }
  if (deferUntilModulesLoaded(ctx)) {
    return;
  }
  const available = pageContext.getExportedFunctions();
  const suggestion = findClosestMatch(fnName, available);
  reportDiagnostic({
    kind: "handler-not-found",
    name: fnName,
    source: "p-on",
    context: partialScopes[0]
  });
  let message = `[DOMBinder] Function "${fnName}" not found.`;
  if (partialScopes.length > 0) {
    message += ` (searched partial scope and global)`;
  }
  message += ` Did you forget to export it?`;
  if (suggestion) {
    message += ` Did you mean "${suggestion}"?`;
  }
  if (available.length > 0) {
    message += ` Available functions: ${available.join(", ")}`;
  }
  console.warn(message);
}

function handleNoModifier(ctx) {
  const {partialName: explicitPartial, fnName: fnName} = parseFunctionReference(ctx.payload.f);
  if (explicitPartial) {
    handleExplicitPartialCall(ctx, explicitPartial, fnName);
  } else {
    handleImplicitScopeCall(ctx, fnName);
  }
}

function dispatchHandler(ctx) {
  if (ctx.isCustomEvent) {
    handleCustomEventNoModifier(ctx);
    return;
  }
  handleNoModifier(ctx);
}

function createModalHandler(el, callbacks) {
  return () => {
    callbacks.onOpenModal({
      selector: getAttrTrimmed(el, "p-modal:selector"),
      params: collectModalParams(el),
      title: getAttrTrimmed(el, "p-modal:title"),
      message: getAttrTrimmed(el, "p-modal:message"),
      cancelLabel: getAttrTrimmed(el, "p-modal:cancel_label"),
      confirmLabel: getAttrTrimmed(el, "p-modal:confirm_label"),
      confirmAction: getAttrTrimmed(el, "p-modal:confirm_action"),
      element: el
    });
  };
}

function urlSafeBase64ToStd(s) {
  let std = s.replace(/-/g, "+").replace(/_/g, "/");
  const pad = (BASE64_BLOCK_SIZE - std.length % BASE64_BLOCK_SIZE) % BASE64_BLOCK_SIZE;
  std += "=".repeat(pad);
  return std;
}

function parsePayload(encodedPayload, el) {
  try {
    return JSON.parse(atob(urlSafeBase64ToStd(encodedPayload)));
  } catch (e) {
    console.error("DOMBinder: Could not decode action payload.", {
      encodedPayload: encodedPayload,
      element: el,
      error: e
    });
    return null;
  }
}

function createActionHandler(key, attrName, isCustomEvent, el, helperRegistry, callbacks) {
  const parts = key.split(".");
  const eventName = parts[0].trim();
  const modifiers = new Set(parts.slice(1));
  if (!eventName) {
    return {
      eventName: "",
      handlerFunc: null
    };
  }
  const listenerOptions = {};
  if (modifiers.has("capture")) {
    listenerOptions.capture = true;
  }
  if (modifiers.has("passive")) {
    listenerOptions.passive = true;
  }
  let firedPayload = null;
  const handlerFunc = event => {
    if (modifiers.has("self") && event.target !== event.currentTarget) {
      return;
    }
    if (modifiers.has("prevent")) {
      event.preventDefault();
    }
    if (modifiers.has("stop")) {
      event.stopPropagation();
    }
    const encodedPayload = el.getAttribute(attrName);
    if (encodedPayload === null) {
      return;
    }
    if (modifiers.has("once") && firedPayload === encodedPayload) {
      return;
    }
    firedPayload = encodedPayload;
    const payload = parsePayload(encodedPayload, el);
    if (!payload) {
      return;
    }
    const resolvedArgs = payload.a ?? [];
    const method = (el.getAttribute("data-pk-action-method") ?? "POST").toUpperCase();
    const ctx = {
      payload: payload,
      resolvedArgs: resolvedArgs,
      el: el,
      event: event,
      method: method,
      helperRegistry: helperRegistry,
      callbacks: callbacks,
      isCustomEvent: isCustomEvent,
      eventName: eventName
    };
    dispatchHandler(ctx);
  };
  const hasOptions = listenerOptions.capture === true || listenerOptions.passive === true;
  return {
    eventName: eventName,
    handlerFunc: handlerFunc,
    listenerOptions: hasOptions ? listenerOptions : void 0
  };
}

function handlerGroupKey(eventName, listenerOptions) {
  if (!listenerOptions) {
    return eventName;
  }
  let key = eventName;
  if (listenerOptions.capture) {
    key += "$capture";
  }
  if (listenerOptions.passive) {
    key += "$passive";
  }
  return key;
}

function addHandler(handlers, eventName, eventHandler, listenerOptions) {
  const key = handlerGroupKey(eventName, listenerOptions);
  if (!handlers.has(key)) {
    handlers.set(key, {
      eventName: eventName,
      funcs: [],
      listenerOptions: listenerOptions
    });
  }
  handlers.get(key)?.funcs.push(eventHandler);
}

function createDOMBinder(helperRegistry, callbacks) {
  const onNavigateLinkClick = event => {
    const linkEl = event.currentTarget;
    const href = linkEl?.getAttribute("href");
    if (!href) {
      return;
    }
    if (isBlockedScheme(href)) {
      event.preventDefault();
      console.error("DOMBinder: Blocked navigation to dangerous URI scheme:", href);
      return;
    }
    if (isNativeScheme(href)) {
      return;
    }
    event.preventDefault();
    const morph = linkEl?.getAttribute("morph") ?? void 0;
    callbacks.onNavigate(href, event, {
      morph: morph
    });
  };
  function bindLinks(rootElement) {
    rootElement.querySelectorAll("a").forEach(linkEl => {
      if (!linkEl.hasAttribute("piko:a")) {
        return;
      }
      linkEl.removeEventListener("click", onNavigateLinkClick);
      linkEl.addEventListener("click", onNavigateLinkClick);
    });
  }
  function bindActions(rootElement) {
    rootElement.querySelectorAll("*").forEach(el => {
      const alreadyBound = new Set(el.getAttribute(BOUND_MARKER)?.split(",").filter(Boolean));
      const handlers = /* @__PURE__ */ new Map;
      const boundNames = [ ...alreadyBound ];
      for (const {name: attrName} of Array.from(el.attributes)) {
        if (alreadyBound.has(attrName)) {
          continue;
        }
        let result = null;
        if (attrName.startsWith("p-on:")) {
          result = createActionHandler(attrName.slice(P_ON_PREFIX_LEN), attrName, false, el, helperRegistry, callbacks);
        } else if (attrName.startsWith("p-event:")) {
          result = createActionHandler(attrName.slice(P_EVENT_PREFIX_LEN), attrName, true, el, helperRegistry, callbacks);
        }
        if (result?.handlerFunc) {
          addHandler(handlers, result.eventName, result.handlerFunc, result.listenerOptions);
          boundNames.push(attrName);
        }
      }
      if (el.hasAttribute("p-modal:selector") && !alreadyBound.has("p-modal:selector")) {
        addHandler(handlers, "click", createModalHandler(el, callbacks));
        boundNames.push("p-modal:selector");
      }
      handlers.forEach(({eventName: eventName, funcs: funcs, listenerOptions: listenerOptions}) => {
        el.addEventListener(eventName, event => {
          for (const handler of funcs) {
            try {
              handler(event);
            } catch (err) {
              console.error("[DOMBinder] Event handler failed:", err);
            }
          }
        }, listenerOptions);
      });
      if (boundNames.length > 0) {
        el.setAttribute(BOUND_MARKER, boundNames.join(","));
      }
    });
  }
  return {
    bind: root => {
      bindLinks(root);
      bindActions(root);
    },
    bindLinks: bindLinks,
    bindActions: bindActions
  };
}

const VISIBILITY_DEBOUNCE_MS = 150;

const INPUT_DEBOUNCE_MS = 400;

const SYNC_BOUND_MARKER = "pk-sync-bound";

const SYNC_TRIGGER_TAGS = [ "SELECT", "INPUT", "PP-SELECT", "PP-CHECKBOX" ];

function extractPrimaryValue(attrValue) {
  if (!attrValue) {
    return "";
  }
  const parts = attrValue.trim().split(/\s+/);
  return parts[parts.length - 1] || "";
}

function gatherFormData(form) {
  if (!form) {
    return void 0;
  }
  const formData2 = new FormData(form);
  const data = {};
  for (const key of new Set(formData2.keys())) {
    data[key] = formData2.getAll(key);
  }
  return data;
}

function isElementVisible(el) {
  const rect = el.getBoundingClientRect();
  return rect.top < window.innerHeight && rect.bottom > 0 && rect.left < window.innerWidth && rect.right > 0 && rect.width > 0 && rect.height > 0;
}

function createUpdateServer(binding) {
  const {containerEl: containerEl, partialSrc: partialSrc, callbacks: callbacks} = binding;
  return async (formData2 = null) => {
    const form = containerEl.closest("form");
    const gatheredData = formData2 ?? gatherFormData(form);
    await callbacks.onRemoteRender({
      src: partialSrc,
      formData: gatheredData,
      patchMethod: "morph",
      childrenOnly: true,
      preservePartialScopes: false,
      ownedAttributes: void 0,
      querySelector: `[partial_src="${partialSrc}"]`,
      patchLocation: containerEl
    });
  };
}

function setupContainerEventListeners(binding) {
  const {containerEl: containerEl, debounceTimers: debounceTimers2} = binding;
  const updateServer = createUpdateServer(binding);
  containerEl.addEventListener("input", _event => {
    clearTimeout(debounceTimers2.get(containerEl));
    debounceTimers2.set(containerEl, setTimeout(() => void updateServer(), INPUT_DEBOUNCE_MS));
  });
  containerEl.addEventListener("change", event => {
    const target = event.target;
    if (!SYNC_TRIGGER_TAGS.includes(target.tagName)) {
      return;
    }
    if (target.tagName === "INPUT" && target.type === "text") {
      return;
    }
    clearTimeout(debounceTimers2.get(containerEl));
    void updateServer();
  });
  containerEl.addEventListener("refresh-partial", event => {
    event.stopPropagation();
    const customEvent = event;
    void updateServer(customEvent.detail?.formData ?? null).then(() => {
      customEvent.detail?.afterMorph?.();
    }).catch(err => {
      console.error("[SyncPartialManager] refresh-partial failed:", err);
    });
  });
}

function createSyncPartialManager(callbacks) {
  const debounceVisibleElements = /* @__PURE__ */ new Set;
  let visibilityDebounceTimer;
  const visibilityState = /* @__PURE__ */ new WeakMap;
  const processVisibleBatch = () => {
    debounceVisibleElements.forEach(el => el.dispatchEvent(new CustomEvent("refresh-partial", {
      bubbles: false
    })));
    debounceVisibleElements.clear();
  };
  const observer = new IntersectionObserver(entries => {
    for (const entry of entries) {
      const containerEl = entry.target;
      const wasVisible = visibilityState.get(containerEl) === "visible";
      if (entry.isIntersecting && !wasVisible) {
        debounceVisibleElements.add(containerEl);
      }
      visibilityState.set(containerEl, entry.isIntersecting ? "visible" : "hidden");
    }
    if (debounceVisibleElements.size > 0) {
      clearTimeout(visibilityDebounceTimer);
      visibilityDebounceTimer = setTimeout(processVisibleBatch, VISIBILITY_DEBOUNCE_MS);
    }
  }, {
    root: null,
    threshold: .1
  });
  return {
    bind(rootElement) {
      const containers = rootElement.querySelectorAll(`[partial_mode="sync"]:not([${SYNC_BOUND_MARKER}])`);
      containers.forEach(containerEl => {
        const partialSrcAttr = containerEl.getAttribute("partial_src");
        const partialSrc = extractPrimaryValue(partialSrcAttr);
        if (!partialSrc) {
          console.warn('SyncPartialManager: A sync container is missing its "partial_src" attribute.', containerEl);
          return;
        }
        const binding = {
          containerEl: containerEl,
          partialSrc: partialSrc,
          callbacks: callbacks,
          debounceTimers: /* @__PURE__ */ new WeakMap
        };
        setupContainerEventListeners(binding);
        requestAnimationFrame(() => requestAnimationFrame(() => {
          visibilityState.set(containerEl, isElementVisible(containerEl) ? "visible" : "hidden");
          observer.observe(containerEl);
        }));
        containerEl.setAttribute(SYNC_BOUND_MARKER, "true");
      });
    }
  };
}

const OFFLINE_BANNER_ID = "ppf-offline-banner";

function createOfflineBanner() {
  const banner = document.createElement("div");
  banner.id = OFFLINE_BANNER_ID;
  banner.setAttribute("role", "alert");
  banner.setAttribute("aria-live", "assertive");
  banner.textContent = "You are offline. Some features may be unavailable.";
  banner.style.cssText = [ "position:fixed", "top:0", "left:0", "right:0", "padding:8px 16px", "background:#f44336", "color:white", "text-align:center", "font-size:14px", "z-index:10000", "display:none" ].join(";");
  return banner;
}

function createNetworkStatus(deps) {
  const {hookManager: hookManager} = deps;
  let online = navigator.onLine;
  const listeners2 = /* @__PURE__ */ new Map;
  listeners2.set("online", /* @__PURE__ */ new Set);
  listeners2.set("offline", /* @__PURE__ */ new Set);
  let banner = document.getElementById(OFFLINE_BANNER_ID);
  if (!banner) {
    banner = createOfflineBanner();
    document.body.appendChild(banner);
  }
  if (!online) {
    banner.style.display = "block";
  }
  const notifyListeners = event => {
    const callbacks = listeners2.get(event);
    if (!callbacks) {
      return;
    }
    for (const callback of callbacks) {
      try {
        callback();
      } catch (error) {
        console.error(`NetworkStatus: Error in ${event} listener:`, error);
      }
    }
  };
  const handleOnline = () => {
    online = true;
    banner.style.display = "none";
    hookManager.emit(HookEvent.NETWORK_ONLINE, {
      timestamp: Date.now()
    });
    notifyListeners("online");
  };
  const handleOffline = () => {
    online = false;
    banner.style.display = "block";
    hookManager.emit(HookEvent.NETWORK_OFFLINE, {
      timestamp: Date.now()
    });
    notifyListeners("offline");
  };
  window.addEventListener("online", handleOnline);
  window.addEventListener("offline", handleOffline);
  return {
    get isOnline() {
      return online;
    },
    on(event, callback) {
      const callbacks = listeners2.get(event);
      if (callbacks) {
        callbacks.add(callback);
      }
      return () => {
        callbacks?.delete(callback);
      };
    },
    destroy() {
      window.removeEventListener("online", handleOnline);
      window.removeEventListener("offline", handleOffline);
      banner.remove();
      listeners2.clear();
    }
  };
}

const ANNOUNCER_ID = "ppf-a11y-announcer";

function createAnnouncerElement() {
  const element = document.createElement("div");
  element.id = ANNOUNCER_ID;
  element.setAttribute("role", "status");
  element.setAttribute("aria-live", "polite");
  element.setAttribute("aria-atomic", "true");
  element.style.cssText = [ "position:absolute", "width:1px", "height:1px", "padding:0", "margin:-1px", "overflow:hidden", "clip:rect(0,0,0,0)", "white-space:nowrap", "border:0" ].join(";");
  return element;
}

function createA11yAnnouncer() {
  let element = document.getElementById(ANNOUNCER_ID);
  if (!element) {
    element = createAnnouncerElement();
    document.body.appendChild(element);
  }
  const announce = (message, priority = "polite") => {
    if (!element) {
      return;
    }
    element.setAttribute("aria-live", priority);
    element.textContent = "";
    requestAnimationFrame(() => {
      if (element) {
        element.textContent = message;
      }
    });
  };
  return {
    announce: announce,
    announceNavigation(pageTitle) {
      announce(`Navigated to ${pageTitle}`);
    },
    announceLoading() {
      announce("Loading page");
    },
    announceError(errorMessage) {
      announce(errorMessage, "assertive");
    },
    destroy() {
      element?.remove();
      element = null;
    }
  };
}

const NO_TRACK_ATTR = "pk-no-track";

const TRACKED_ATTR = "data-pk-tracked";

const CHECKED_KEY_PREFIX = "__checked_";

function isInsideNoTrackContainer(el) {
  return el.closest(`[${NO_TRACK_ATTR}]`) !== null;
}

function collectSnapshotEntries(form, includeField) {
  const entries = [];
  for (const [key, value] of new FormData(form).entries()) {
    if (typeof value === "string" && includeField(key)) {
      entries.push([ key, value ]);
    }
  }
  const checkboxes = form.querySelectorAll('input[type="checkbox"], input[type="radio"]');
  for (const checkbox of checkboxes) {
    if (checkbox.name && includeField(checkbox.name)) {
      entries.push([ `${CHECKED_KEY_PREFIX}${checkbox.name}_${checkbox.value}`, String(checkbox.checked) ]);
    }
  }
  return entries;
}

function serialiseEntries(entries) {
  entries.sort((a, b) => a[0].localeCompare(b[0]));
  return JSON.stringify(entries);
}

function getFormSnapshot(tracked) {
  const excludedNames = collectNoTrackFieldNames(tracked.form);
  for (const name of collectPendingFieldNames(tracked)) {
    excludedNames.add(name);
  }
  return serialiseEntries(collectSnapshotEntries(tracked.form, name => !excludedNames.has(name)));
}

function collectElementFieldNames(form, element) {
  const names = /* @__PURE__ */ new Set;
  const ownName = element.getAttribute("name");
  if (ownName) {
    names.add(ownName);
  }
  const controls = form.elements;
  for (let i = 0; i < controls.length; i++) {
    const control = controls[i];
    if (control.name && element.contains(control)) {
      names.add(control.name);
    }
  }
  return names;
}

function collectPendingFieldNames(tracked) {
  const names = /* @__PURE__ */ new Set;
  for (const element of tracked.pendingElements) {
    for (const name of collectElementFieldNames(tracked.form, element)) {
      names.add(name);
    }
  }
  return names;
}

function isKeyForFields(key, names) {
  if (names.has(key)) {
    return true;
  }
  if (!key.startsWith(CHECKED_KEY_PREFIX)) {
    return false;
  }
  const rest = key.slice(CHECKED_KEY_PREFIX.length);
  for (const name of names) {
    if (rest.startsWith(`${name}_`)) {
      return true;
    }
  }
  return false;
}

function addFieldsToSnapshot(tracked, names) {
  const noTrackNames = collectNoTrackFieldNames(tracked.form);
  const kept = JSON.parse(tracked.initialSnapshot).filter(([key]) => !isKeyForFields(key, names));
  const added = collectSnapshotEntries(tracked.form, name => names.has(name) && !noTrackNames.has(name));
  tracked.initialSnapshot = serialiseEntries([ ...kept, ...added ]);
}

function collectNoTrackFieldNames(form) {
  const excluded = /* @__PURE__ */ new Set;
  const elements = form.elements;
  for (let i = 0; i < elements.length; i++) {
    const el = elements[i];
    if (el.name && isInsideNoTrackContainer(el)) {
      excluded.add(el.name);
    }
  }
  return excluded;
}

function getFormId(form) {
  if (form.id) {
    return form.id;
  }
  const action = form.action || "no-action";
  const forms = document.querySelectorAll("form");
  const index = Array.from(forms).indexOf(form);
  return `form-${index}-${action.slice(-20)}`;
}

function diffSnapshots(initial, current) {
  const initialEntries = JSON.parse(initial);
  const currentEntries = JSON.parse(current);
  const initialMap = new Map(initialEntries);
  const currentMap = new Map(currentEntries);
  const diffs = [];
  for (const [key, value] of currentMap) {
    const initialValue = initialMap.get(key);
    if (initialValue === void 0) {
      diffs.push({
        field: key,
        initial: "(absent)",
        current: value
      });
    } else if (initialValue !== value) {
      diffs.push({
        field: key,
        initial: initialValue,
        current: value
      });
    }
  }
  for (const [key, value] of initialMap) {
    if (!currentMap.has(key)) {
      diffs.push({
        field: key,
        initial: value,
        current: "(absent)"
      });
    }
  }
  return diffs;
}

function updateDirtyState(form, trackedForms, hookManager) {
  const tracked = trackedForms.get(form);
  if (!tracked || tracked.snapshotPending) {
    return;
  }
  const currentSnapshot = getFormSnapshot(tracked);
  const wasDirty = tracked.isDirty;
  tracked.isDirty = currentSnapshot !== tracked.initialSnapshot;
  if (tracked.isDirty && !wasDirty) {
    const diffs = diffSnapshots(tracked.initialSnapshot, currentSnapshot);
    console.warn(`[pk] Form "${getFormId(form)}" is now dirty. Changed fields:`, diffs, `\n\nIf this form should not trigger unsaved changes warnings, add the "pk-no-track" attribute to the <form> element.\nIf a custom element is incorrectly reporting a changed value, check that its setFormValue() call in connectedCallback matches the server-rendered initial state.`);
    hookManager.emit(HookEvent.FORM_DIRTY, {
      formId: getFormId(form),
      timestamp: Date.now()
    });
  } else if (!tracked.isDirty && wasDirty) {
    hookManager.emit(HookEvent.FORM_CLEAN, {
      formId: getFormId(form),
      timestamp: Date.now()
    });
  }
}

function createFormInputHandler(trackedForms, hookManager) {
  return event => {
    const target = event.target;
    if (!target) {
      return;
    }
    const form = target.closest("form");
    if (form instanceof HTMLFormElement && trackedForms.has(form)) {
      updateDirtyState(form, trackedForms, hookManager);
    }
  };
}

function checkHasDirtyForms(trackedForms, hookManager) {
  for (const tracked of trackedForms.values()) {
    updateDirtyState(tracked.form, trackedForms, hookManager);
    if (tracked.isDirty) {
      return true;
    }
  }
  return false;
}

function containsCustomElements(form) {
  const allElements = form.querySelectorAll("*");
  for (const el of allElements) {
    if (el.localName.includes("-")) {
      return true;
    }
  }
  return false;
}

function waitForSettle() {
  return new Promise(resolve => requestAnimationFrame(() => {
    requestAnimationFrame(() => resolve());
  }));
}

function isStillTracked(tracked, trackedForms) {
  return trackedForms.get(tracked.form) === tracked;
}

async function recordReadySnapshot(tracked, trackedForms) {
  await waitForSettle();
  if (!isStillTracked(tracked, trackedForms)) {
    return;
  }
  tracked.initialSnapshot = getFormSnapshot(tracked);
  tracked.snapshotPending = false;
}

async function addElementWhenDefined(tracked, element, readySnapshot, trackedForms) {
  await Promise.all([ customElements.whenDefined(element.localName), readySnapshot ]);
  await waitForSettle();
  if (!isStillTracked(tracked, trackedForms)) {
    return;
  }
  const names = collectElementFieldNames(tracked.form, element);
  tracked.pendingElements.delete(element);
  addFieldsToSnapshot(tracked, names);
}

function deferFormSnapshot(tracked, trackedForms) {
  for (const element of tracked.form.querySelectorAll(":not(:defined)")) {
    tracked.pendingElements.add(element);
  }
  const readySnapshot = recordReadySnapshot(tracked, trackedForms);
  for (const element of tracked.pendingElements) {
    void addElementWhenDefined(tracked, element, readySnapshot, trackedForms);
  }
}

function internalTrackForm(form, trackedForms) {
  if (trackedForms.has(form) || form.hasAttribute(NO_TRACK_ATTR)) {
    return;
  }
  const tracked = {
    form: form,
    initialSnapshot: "",
    isDirty: false,
    snapshotPending: false,
    pendingElements: /* @__PURE__ */ new Set
  };
  trackedForms.set(form, tracked);
  if (containsCustomElements(form)) {
    tracked.snapshotPending = true;
    deferFormSnapshot(tracked, trackedForms);
  } else {
    tracked.initialSnapshot = getFormSnapshot(tracked);
  }
  form.setAttribute(TRACKED_ATTR, "true");
}

function collectForms(node) {
  const forms = [];
  if (node instanceof HTMLFormElement && !node.hasAttribute(NO_TRACK_ATTR)) {
    forms.push(node);
  }
  if (node instanceof HTMLElement) {
    const nested = node.querySelectorAll("form:not([pk-no-track])");
    for (const form of nested) {
      forms.push(form);
    }
  }
  return forms;
}

function createFormObserver(trackedForms) {
  return new MutationObserver(mutations => {
    for (const mutation of mutations) {
      for (const node of mutation.addedNodes) {
        for (const form of collectForms(node)) {
          internalTrackForm(form, trackedForms);
        }
      }
      for (const node of mutation.removedNodes) {
        for (const form of collectForms(node)) {
          trackedForms.delete(form);
          form.removeAttribute(TRACKED_ATTR);
        }
      }
    }
  });
}

function createFormSubmitHandler(trackedForms, hookManager) {
  return event => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement)) {
      return;
    }
    const tracked = trackedForms.get(form);
    if (!tracked) {
      return;
    }
    tracked.initialSnapshot = getFormSnapshot(tracked);
    tracked.snapshotPending = false;
    const wasDirty = tracked.isDirty;
    tracked.isDirty = false;
    if (wasDirty) {
      hookManager.emit(HookEvent.FORM_CLEAN, {
        formId: getFormId(form),
        timestamp: Date.now()
      });
    }
  };
}

function createBeforeUnloadHandler(hasDirtyForms) {
  return event => {
    if (hasDirtyForms()) {
      event.preventDefault();
      event.returnValue = "";
    }
  };
}

function setupFormListeners(trackedForms, handleFormInput, handleFormSubmit, handleBeforeUnload) {
  const formObserver = createFormObserver(trackedForms);
  formObserver.observe(document.body, {
    childList: true,
    subtree: true
  });
  document.addEventListener("input", handleFormInput);
  document.addEventListener("change", handleFormInput);
  document.addEventListener("submit", handleFormSubmit);
  window.addEventListener("beforeunload", handleBeforeUnload);
  return formObserver;
}

function createFormStateManager(deps) {
  const {hookManager: hookManager} = deps;
  const confirmFn = deps.confirmFn ?? (message => window.confirm(message));
  const trackedForms = /* @__PURE__ */ new Map;
  const handleFormInput = createFormInputHandler(trackedForms, hookManager);
  const hasDirtyForms = () => checkHasDirtyForms(trackedForms, hookManager);
  const handleBeforeUnload = createBeforeUnloadHandler(hasDirtyForms);
  const handleFormSubmit = createFormSubmitHandler(trackedForms, hookManager);
  const formObserver = setupFormListeners(trackedForms, handleFormInput, handleFormSubmit, handleBeforeUnload);
  return {
    trackForm(form) {
      internalTrackForm(form, trackedForms);
    },
    untrackForm(form) {
      trackedForms.delete(form);
      form.removeAttribute(TRACKED_ATTR);
    },
    markFormClean(form) {
      const tracked = trackedForms.get(form);
      if (!tracked) {
        return;
      }
      tracked.initialSnapshot = getFormSnapshot(tracked);
      tracked.snapshotPending = false;
      const wasDirty = tracked.isDirty;
      tracked.isDirty = false;
      if (wasDirty) {
        hookManager.emit(HookEvent.FORM_CLEAN, {
          formId: getFormId(form),
          timestamp: Date.now()
        });
      }
    },
    hasDirtyForms: hasDirtyForms,
    getDirtyFormIds() {
      const dirty = [];
      for (const tracked of trackedForms.values()) {
        updateDirtyState(tracked.form, trackedForms, hookManager);
        if (tracked.isDirty) {
          dirty.push(getFormId(tracked.form));
        }
      }
      return dirty;
    },
    confirmNavigation: () => !hasDirtyForms() || confirmFn("You have unsaved changes. Leave anyway?"),
    scanAndTrackForms(root = document.body) {
      for (const form of trackedForms.keys()) {
        if (!document.contains(form)) {
          trackedForms.delete(form);
        }
      }
      const forms = root.querySelectorAll("form:not([pk-no-track])");
      for (const form of forms) {
        internalTrackForm(form, trackedForms);
      }
    },
    untrackAll() {
      for (const form of trackedForms.keys()) {
        form.removeAttribute(TRACKED_ATTR);
      }
      trackedForms.clear();
    },
    destroy() {
      formObserver.disconnect();
      document.removeEventListener("input", handleFormInput);
      document.removeEventListener("change", handleFormInput);
      document.removeEventListener("submit", handleFormSubmit);
      window.removeEventListener("beforeunload", handleBeforeUnload);
      trackedForms.clear();
    }
  };
}

function forbidsStore(response) {
  const cacheControl = response.headers.get("Cache-Control");
  if (!cacheControl) {
    return false;
  }
  return cacheControl.split(",").some(directive => directive.trim().toLowerCase() === "no-store");
}

async function readWithProgress(response, onProgress) {
  const lenHeader = response.headers.get("Content-Length");
  if (!lenHeader) {
    return response.text();
  }
  const totalSize = parseInt(lenHeader, 10);
  if (isNaN(totalSize) || totalSize <= 0) {
    return response.text();
  }
  if (forbidsStore(response)) {
    const text = await response.text();
    onProgress(totalSize, totalSize);
    return text;
  }
  const reader = response.body?.getReader();
  if (!reader) {
    return response.text();
  }
  let loaded = 0;
  const chunks = [];
  while (true) {
    const {done: done, value: value} = await reader.read();
    if (done) {
      break;
    }
    if (!value) {
      continue;
    }
    chunks.push(value);
    loaded += value.length;
    onProgress(loaded, totalSize);
  }
  const combined = new Uint8Array(loaded);
  let position = 0;
  for (const chunk of chunks) {
    combined.set(chunk, position);
    position += chunk.length;
  }
  return new TextDecoder("utf-8").decode(combined);
}

function bindDebugContext(options) {
  return {
    ...options,
    onHeadersReceived: options.onHeadersReceived ? debugBind(options.onHeadersReceived) : void 0,
    onProgress: options.onProgress ? debugBind(options.onProgress) : void 0
  };
}

function createFetchClient(deps = {}) {
  const http = deps.http ?? browserHTTPOperations;
  let controller = null;
  return {
    async get(url, options = {}) {
      if (debugTracer()) {
        options = bindDebugContext(options);
      }
      try {
        controller = new AbortController;
        const debugHeaders = debugRequest(url, void 0);
        const response = await http.fetch(url, {
          method: "GET",
          ...debugHeaders ? {
            headers: debugHeaders
          } : {},
          credentials: "same-origin",
          signal: controller.signal
        });
        if (!response.ok) {
          return [ false, null ];
        }
        options.onHeadersReceived?.(response.headers, response.url);
        let text;
        if (options.onProgress) {
          text = await readWithProgress(response, options.onProgress);
        } else {
          text = await response.text();
        }
        return [ true, text ];
      } catch (error) {
        if (error instanceof DOMException && error.name === "AbortError") {
          throw error;
        }
        console.error("FetchClient.get error:", error);
        return [ false, null ];
      }
    },
    async post(url, body, headers = {}) {
      controller = new AbortController;
      return http.fetch(url, {
        method: "POST",
        headers: debugRequest(url, headers),
        body: body,
        credentials: "same-origin",
        signal: controller.signal
      });
    },
    abort() {
      controller?.abort();
      controller = null;
    },
    getController() {
      return controller;
    }
  };
}

function resolveAgainstDocument(urlValue) {
  return new URL(urlValue, pageLocation()?.href ?? "");
}

function pageLocation() {
  const location2 = globalThis.location;
  return location2;
}

function appendRawQuery(urlValue, name, value) {
  const separator = urlValue.includes("?") ? "&" : "?";
  return `${urlValue}${separator}${encodeURIComponent(name)}=${encodeURIComponent(value)}`;
}

function addFragmentQuery(urlValue) {
  try {
    const parsedUrl = resolveAgainstDocument(urlValue);
    parsedUrl.searchParams.set("_f", "1");
    return parsedUrl.toString();
  } catch {
    return appendRawQuery(urlValue, "_f", "1");
  }
}

function landedPageUrl(responseUrl, requestedUrl) {
  if (!responseUrl) {
    return null;
  }
  let landed;
  try {
    landed = new URL(responseUrl);
  } catch {
    return null;
  }
  landed.search = withoutFragmentParameter(landed.search);
  const hashIndex = requestedUrl.indexOf("#");
  landed.hash = hashIndex >= 0 ? requestedUrl.slice(hashIndex) : "";
  return landed.toString();
}

function withoutFragmentParameter(search) {
  const query = search.startsWith("?") ? search.slice(1) : search;
  const kept = query.split("&").filter(part => part !== "" && queryPartName(part) !== "_f");
  return kept.length > 0 ? `?${kept.join("&")}` : "";
}

function queryPartName(part) {
  const equalsIndex = part.indexOf("=");
  const rawName = (equalsIndex >= 0 ? part.slice(0, equalsIndex) : part).replace(/\+/g, " ");
  try {
    return decodeURIComponent(rawName);
  } catch {
    return rawName;
  }
}

function isSamePageUrl(first, second) {
  return first.origin === second.origin && first.pathname === second.pathname && pageQuery(first) === pageQuery(second);
}

function pageQuery(url) {
  const params = new URLSearchParams(url.search);
  params.delete("_f");
  params.sort();
  return params.toString();
}

function buildRemoteUrl(base, args) {
  let urlObj;
  try {
    urlObj = resolveAgainstDocument(base);
  } catch {
    let raw = appendRawQuery(base, "_f", "1");
    for (const [paramName, paramValue] of Object.entries(args)) {
      raw = appendRawQuery(raw, paramName, String(paramValue));
    }
    return raw;
  }
  urlObj.searchParams.set("_f", "1");
  for (const [paramName, paramValue] of Object.entries(args)) {
    urlObj.searchParams.set(paramName, String(paramValue));
  }
  return urlObj.toString();
}

function isSameDomain(loc) {
  return loc.hostname === window.location.hostname;
}

function isSameOriginUrl(urlValue) {
  const pageOrigin = pageLocation()?.origin;
  if (!pageOrigin) {
    return false;
  }
  try {
    return new URL(urlValue).origin === pageOrigin;
  } catch {
    return false;
  }
}

const PROGRESS_MAX = 100;

const OTHER_RUNTIME_NAVIGATION_ERROR = "The server runs a different runtime build";

function safeInvokeCallback(callback, url) {
  if (!callback) {
    return;
  }
  try {
    callback(url);
  } catch (error) {
    console.error("[Router] Error in navigation callback:", {
      url: url,
      callback: callback.name || "anonymous",
      error: error
    });
  }
}

function emitNavigationError(deps, targetUrl, errorMessage, displayMessage) {
  deps.errorDisplay.show(displayMessage ?? `Navigation to ${targetUrl} failed. Loading full page...`);
  deps.a11yAnnouncer?.announceError("Navigation failed");
  deps.hookManager?.emit(HookEvent.NAVIGATION_ERROR, {
    url: targetUrl,
    error: errorMessage,
    timestamp: Date.now()
  });
  deps.windowOps.setLocationHref(targetUrl);
}

async function fetchPageFragment(deps, targetUrl) {
  const observed = {
    fromOtherRuntime: false,
    responseUrl: ""
  };
  try {
    const [success, htmlString] = await deps.fetchClient.get(addFragmentQuery(targetUrl), {
      onHeadersReceived: (headers, responseUrl) => {
        observed.responseUrl = responseUrl;
        deps.loader.headersReceived();
        observed.fromOtherRuntime = deps.runtimeVersionGate.observe(headers);
        if (observed.fromOtherRuntime) {
          deps.fetchClient.abort();
        }
      },
      onProgress: (loaded, total) => {
        if (total > 0) {
          deps.loader.setProgress(PROGRESS_MAX / 2 + loaded / total * (PROGRESS_MAX / 2));
        }
      }
    });
    if (observed.fromOtherRuntime) {
      return {
        html: null,
        fromOtherRuntime: true,
        responseUrl: observed.responseUrl
      };
    }
    return {
      html: success ? htmlString : null,
      fromOtherRuntime: false,
      responseUrl: observed.responseUrl
    };
  } catch (error) {
    if (observed.fromOtherRuntime && isAbortError(error)) {
      return {
        html: null,
        fromOtherRuntime: true,
        responseUrl: observed.responseUrl
      };
    }
    throw error;
  }
}

function settleOnLandedUrl(windowOps, targetUrl, responseUrl) {
  const landed = landedPageUrl(responseUrl, targetUrl);
  if (landed === null) {
    return targetUrl;
  }
  const origin = windowOps.getLocationOrigin();
  const landedUrl = new URL(landed);
  if (landedUrl.origin !== origin) {
    windowOps.setLocationHref(landed);
    return null;
  }
  if (isSamePageUrl(landedUrl, new URL(targetUrl, origin))) {
    return targetUrl;
  }
  windowOps.historyReplaceState(windowOps.getHistoryState(), "", landed);
  return landed;
}

function isAbortError(error) {
  return error instanceof DOMException && error.name === "AbortError";
}

function loadFullPageForOtherRuntime(deps, targetUrl) {
  console.error("[Router] The server runs a different runtime build; loading the full page.", {
    url: targetUrl
  });
  deps.hookManager?.emit(HookEvent.NAVIGATION_ERROR, {
    url: targetUrl,
    error: OTHER_RUNTIME_NAVIGATION_ERROR,
    timestamp: Date.now()
  });
  deps.windowOps.locationReload();
}

function updateHistoryState(windowOps, targetUrl, replaceHistory) {
  const existingState = windowOps.getHistoryState();
  const currentState = {
    ...typeof existingState === "object" && existingState !== null ? existingState : {},
    scrollY: windowOps.getScrollY()
  };
  windowOps.historyReplaceState(currentState, "", windowOps.getLocationHref());
  const newState = {
    scrollY: 0
  };
  if (replaceHistory) {
    windowOps.historyReplaceState(newState, "", targetUrl);
  } else {
    windowOps.historyPushState(newState, "", targetUrl);
  }
  noteShownPartialHistory([]);
}

function emitNavigationSuccess(deps, ctx, pageTitle) {
  const duration = Date.now() - ctx.startTime;
  deps.a11yAnnouncer?.announceNavigation(pageTitle);
  deps.hookManager?.emit(HookEvent.NAVIGATION_COMPLETE, {
    url: ctx.targetUrl,
    previousUrl: ctx.previousUrl,
    timestamp: Date.now(),
    duration: duration
  });
  deps.hookManager?.emit(HookEvent.PAGE_VIEW, {
    url: ctx.targetUrl,
    title: pageTitle,
    referrer: ctx.previousUrl,
    isInitialLoad: false,
    timestamp: Date.now()
  });
  deps.formStateManager?.scanAndTrackForms();
}

function handleNavigationError(deps, targetUrl, error) {
  if (isAbortError(error)) {
    console.warn("Fetch aborted:", targetUrl);
    return;
  }
  console.error("navigateTo error:", error);
  const errorMessage = error instanceof Error ? error.message : "Unknown error";
  emitNavigationError(deps, targetUrl, errorMessage);
}

function shouldCancelNavigation(isPopNavigation, formStateManager) {
  if (isPopNavigation) {
    return false;
  }
  return Boolean(formStateManager?.hasDirtyForms() && !formStateManager.confirmNavigation());
}

function emitNavigationStart(deps, ctx, localBeforeNavigate) {
  safeInvokeCallback(localBeforeNavigate, ctx.targetUrl);
  deps.hookManager?.emit(HookEvent.NAVIGATION_START, {
    url: ctx.targetUrl,
    previousUrl: ctx.previousUrl,
    timestamp: ctx.startTime
  });
  deps.a11yAnnouncer?.announceLoading();
}

function buildScrollOptions(ctx, options, windowOps) {
  const hash = new URL(ctx.targetUrl, windowOps.getLocationOrigin()).hash;
  return {
    restoreScrollY: ctx.isPopNavigation ? options.restoreScrollY : void 0,
    hash: !ctx.isPopNavigation || options.restoreScrollY === void 0 ? hash : void 0,
    morph: options.morph
  };
}

async function performNavigation(state, deps, targetUrl, event, options) {
  const {fetchClient: fetchClient, loader: loader, windowOps: windowOps, formStateManager: formStateManager, runtimeVersionGate: runtimeVersionGate2} = deps;
  if (event) {
    event.preventDefault();
  }
  const isPopNavigation = Boolean(options.isPopState);
  if (shouldCancelNavigation(isPopNavigation, formStateManager)) {
    return;
  }
  formStateManager?.untrackAll();
  if (state.navigating) {
    fetchClient.abort();
  }
  state.navigating = true;
  const navigationId = ++state.navigationId;
  loader.show();
  const ctx = {
    targetUrl: targetUrl,
    previousUrl: windowOps.getLocationHref(),
    startTime: Date.now(),
    isPopNavigation: isPopNavigation,
    options: options
  };
  const localBeforeNavigate = options.beforeNavigate ?? state.globalConfig.beforeNavigate;
  const localAfterNavigate = options.afterNavigate ?? state.globalConfig.afterNavigate;
  emitNavigationStart(deps, ctx, localBeforeNavigate);
  const context = debugContext();
  const navigationSpan = debugTracer() ? debugSpan("route.navigation", navigationPath(targetUrl, ctx.previousUrl)) : void 0;
  try {
    if (!isPopNavigation) {
      updateHistoryState(windowOps, targetUrl, options.replaceHistory);
    }
    state.renderedPathname = new URL(targetUrl, windowOps.getLocationOrigin()).pathname;
    if (runtimeVersionGate2.isStale()) {
      loadFullPageForOtherRuntime(deps, targetUrl);
      return;
    }
    const fragment = await fetchPageFragment(deps, targetUrl);
    if (navigationId === state.navigationId) {
      await showFetchedPage(state, deps, ctx, fragment);
    }
  } catch (error) {
    handleNavigationError(deps, targetUrl, error);
  } finally {
    navigationSpan?.();
    if (navigationId === state.navigationId) {
      state.navigating = false;
      loader.hide();
    }
    debugRun(context, () => safeInvokeCallback(localAfterNavigate, targetUrl));
  }
}

function navigationPath(targetUrl, baseUrl) {
  try {
    return new URL(targetUrl, baseUrl).pathname;
  } catch {
    return "";
  }
}

function watchFocusChanges(windowOps) {
  let moved = false;
  const listener = () => {
    moved = true;
  };
  windowOps.addEventListener("focusin", listener);
  return {
    moved: () => moved,
    stop: () => windowOps.removeEventListener("focusin", listener)
  };
}

async function showFetchedPage(state, deps, ctx, fragment) {
  const {onPageLoad: onPageLoad, windowOps: windowOps, domOps: domOps} = deps;
  const {targetUrl: targetUrl, options: options} = ctx;
  if (fragment.fromOtherRuntime) {
    loadFullPageForOtherRuntime(deps, targetUrl);
    return;
  }
  const pageUrl = settleOnLandedUrl(windowOps, targetUrl, fragment.responseUrl);
  if (pageUrl === null) {
    return;
  }
  state.renderedPathname = new URL(pageUrl, windowOps.getLocationOrigin()).pathname;
  if (!fragment.html) {
    emitNavigationError(deps, targetUrl, "Fetch failed");
    return;
  }
  const parsedDocument = domOps.parseHTML(fragment.html);
  if (!parsedDocument.querySelector("#app")) {
    emitNavigationError(deps, targetUrl, "No #app in response", "No #app in fragment. Loading full page...");
    return;
  }
  const scrollOptions = buildScrollOptions(ctx, options, windowOps);
  const focusWatch = watchFocusChanges(windowOps);
  try {
    await debugRun(debugContext(), () => onPageLoad(parsedDocument, pageUrl, scrollOptions));
  } finally {
    focusWatch.stop();
  }
  focusMainContent(domOps, focusWatch.moved());
  emitNavigationSuccess(deps, ctx, parsedDocument.title || document.title);
}

function focusMainContent(domOps, focusMovedDuringLoad) {
  const mainContent = domOps.querySelector('[role="main"], main, #app');
  if (mainContent) {
    const focused = domOps.getActiveElement();
    if (focusMovedDuringLoad && focused && focused !== mainContent && mainContent.contains(focused)) {
      return;
    }
    const hadTabIndex = mainContent.hasAttribute("tabindex");
    const originalTabIndex = mainContent.getAttribute("tabindex");
    mainContent.setAttribute("tabindex", "-1");
    mainContent.focus({
      preventScroll: true
    });
    if (hadTabIndex && originalTabIndex !== null) {
      mainContent.setAttribute("tabindex", originalTabIndex);
    } else if (!hadTabIndex) {
      mainContent.removeAttribute("tabindex");
    }
  }
}

function restorePartialsInPlace(state, deps, location2, records, previousRecords, restore) {
  const {windowOps: windowOps, fetchClient: fetchClient} = deps;
  if (records.length === 0 || location2.pathname !== state.renderedPathname) {
    return false;
  }
  if (state.navigating) {
    fetchClient.abort();
    state.navigationId++;
    state.navigating = false;
    deps.loader.hide();
  }
  const pending = restore(records, location2, previousRecords);
  if (!pending) {
    return false;
  }
  void pending.catch(error => {
    console.error("[Router] Failed to restore partials from history; loading the full page.", error);
    windowOps.locationReload();
  });
  return true;
}

function createRouter(deps) {
  const windowOps = deps.windowOps ?? browserWindowOperations;
  const domOps = deps.domOps ?? browserDOMOperations;
  const state = {
    navigating: false,
    navigationId: 0,
    globalConfig: {},
    renderedPathname: windowOps.getLocation().pathname
  };
  const restorePartialHistory = deps.restorePartialHistory ?? createPartialHistoryRestorer();
  windowOps.setScrollRestoration("manual");
  noteShownPartialHistory(readPartialHistoryRecords(windowOps.getHistoryState()));
  const navDeps = {
    fetchClient: deps.fetchClient,
    loader: deps.loader,
    errorDisplay: deps.errorDisplay,
    onPageLoad: deps.onPageLoad,
    windowOps: windowOps,
    domOps: domOps,
    hookManager: deps.hookManager,
    formStateManager: deps.formStateManager,
    a11yAnnouncer: deps.a11yAnnouncer,
    runtimeVersionGate: deps.runtimeVersionGate ?? runtimeVersionGate
  };
  const navigateTo = (targetUrl, event, options = {}) => performNavigation(state, navDeps, targetUrl, event, options);
  const popstateHandler = () => {
    const location2 = windowOps.getLocation();
    if (!isSameDomain(location2)) {
      windowOps.locationReload();
      return;
    }
    const historyState = windowOps.getHistoryState();
    const records = readPartialHistoryRecords(historyState);
    const previousRecords = shownPartialHistoryRecords();
    noteShownPartialHistory(records);
    if (restorePartialsInPlace(state, navDeps, location2, records, previousRecords, restorePartialHistory)) {
      return;
    }
    const restoreScrollY = historyState?.scrollY;
    void navigateTo(windowOps.getLocationHref(), void 0, {
      replaceHistory: true,
      isPopState: true,
      restoreScrollY: restoreScrollY
    });
  };
  windowOps.addEventListener("popstate", popstateHandler);
  return {
    navigateTo: navigateTo,
    isNavigating: () => state.navigating,
    setConfig: config => {
      state.globalConfig = config;
    },
    destroy: () => windowOps.removeEventListener("popstate", popstateHandler)
  };
}

const HASH_SHIFT = 5;

const HASH_RADIX = 36;

function sha1(str) {
  let h = 0;
  const length = str.length;
  for (let i = 0; i < length; i++) {
    h = (h << HASH_SHIFT) - h + str.charCodeAt(i) | 0;
  }
  return h.toString(HASH_RADIX);
}

function buildFormData(input) {
  if (input instanceof URLSearchParams) {
    return input;
  }
  const params = new URLSearchParams;
  if (input instanceof FormData) {
    for (const [key, value] of input.entries()) {
      if (typeof value === "string") {
        params.append(key, value);
      }
    }
    return params;
  }
  if (input instanceof Map || typeof input === "object") {
    const entries = input instanceof Map ? input.entries() : Object.entries(input);
    for (const [key, value] of entries) {
      if (Array.isArray(value)) {
        value.forEach(v => {
          if (v !== null && v !== void 0) {
            params.append(key, String(v));
          }
        });
      } else if (value !== null && value !== void 0) {
        params.append(key, String(value));
      }
    }
    return params;
  }
  console.warn("RemoteRenderer: `options.formData` was provided but is not a recognised type. Ignoring.");
  return void 0;
}

function processStyleBlocks(parsedDoc, domOps) {
  const styleBlocks = parsedDoc.querySelectorAll("style[pk-page]");
  styleBlocks.forEach(srcStyleEl => {
    const cssText = srcStyleEl.textContent ?? "";
    if (!cssText.trim()) {
      return;
    }
    const pageId = parsedDoc.querySelector("#app")?.dataset.pageid;
    const styleKey = pageId ?? sha1(cssText);
    if (domOps.getHead().querySelector(`style[data-pk-style-key="${styleKey}"]`)) {
      return;
    }
    const newStyleEl = domOps.createElement("style");
    newStyleEl.setAttribute("pk-page", "");
    newStyleEl.setAttribute("data-pk-style-key", styleKey);
    newStyleEl.textContent = cssText;
    domOps.getHead().appendChild(applyPageCSPToken(newStyleEl));
  });
}

function syncPatchAttributes(target, sourceEl) {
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

function applyPatch(ctx) {
  const {target: target, sourceEl: sourceEl, patchMethod: patchMethod, onDOMUpdated: onDOMUpdated, domOps: domOps} = ctx;
  const {patchLocation: patchLocation} = target;
  if (patchLocation.hasAttribute("partial")) {
    _executeBeforeRender(patchLocation);
  }
  if (patchMethod === "morph") {
    fragmentMorpher(patchLocation, sourceEl, {
      childrenOnly: target.childrenOnly,
      preservePartialScopes: target.preservePartialScopes,
      ownedAttributes: target.ownedAttributes,
      getNodeKey: getNodeKey,
      onNodeAdded(node) {
        if (node.nodeType === 1) {
          onDOMUpdated(node);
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
  if (patchLocation.hasAttribute("partial")) {
    _executeAfterRender(patchLocation);
    _executeUpdated(patchLocation, {
      patchMethod: patchMethod
    });
  }
}

function findSourceElement(rootEl, selector) {
  if (!selector) {
    return rootEl;
  }
  const matched = rootEl.querySelector(selector);
  if (!matched) {
    console.warn(`RemoteRenderer: selector "${selector}" not found`);
    reportDiagnostic({
      kind: "fragment-selector-not-found",
      name: selector,
      source: "remoteRender"
    });
  }
  return matched ?? rootEl;
}

function buildTargetsList(options) {
  const targets = options.targets ?? [];
  if (options.querySelector ?? options.patchLocation) {
    targets.push({
      querySelector: options.querySelector ?? void 0,
      patchLocation: options.patchLocation ?? void 0,
      patchMethod: options.patchMethod ?? void 0,
      patchAttributes: options.patchAttributes ?? void 0,
      childrenOnly: options.childrenOnly ?? true,
      preservePartialScopes: options.preservePartialScopes ?? void 0,
      ownedAttributes: options.ownedAttributes ?? void 0
    });
  }
  return targets;
}

async function fetchFragment(fullUrl, options, ctx, signal) {
  const fetchOptions = {
    method: "GET",
    signal: signal
  };
  if (options.formData) {
    fetchOptions.method = "POST";
    const body = buildFormData(options.formData);
    if (body) {
      fetchOptions.body = body.toString();
      fetchOptions.headers = {
        "Content-Type": "application/x-www-form-urlencoded"
      };
    }
  }
  const response = await ctx.http.fetch(fullUrl, fetchOptions);
  ctx.runtimeVersionGate.observe(response.headers);
  if (!response.ok) {
    console.error("RemoteRenderer: fetch failed", response.status, response.statusText);
    return {
      kind: "failed"
    };
  }
  const responseType = response.headers.get("X-PP-Response-Support");
  if (responseType !== "fragment-patch") {
    console.error(`RemoteRenderer: expected 'fragment-patch' response but got '${responseType ?? "none"}'. Reloading page.`);
    ctx.windowOps.locationReload();
    return {
      kind: "reloading"
    };
  }
  const linkHeader = response.headers.get("Link");
  if (linkHeader) {
    ctx.linkHeaderParser.parseAndApply(linkHeader);
  }
  return {
    kind: "html",
    html: await response.text()
  };
}

async function reloadCachedModules(parsedDoc, moduleLoader) {
  const moduleScripts = parsedDoc.querySelectorAll('script[type="module"]');
  const cachedScripts = [];
  for (const scriptEl of Array.from(moduleScripts)) {
    const src = scriptEl.getAttribute("src");
    if (src && moduleLoader.hasLoaded(src)) {
      cachedScripts.push(src);
    }
  }
  await moduleLoader.loadFromDocumentAsync(parsedDoc);
  if (cachedScripts.length > 0) {
    const pageContext = getGlobalPageContext();
    for (const src of cachedScripts) {
      void pageContext.loadModule(src).catch(err => {
        console.error("[RemoteRenderer] Failed to reload cached module:", err);
      });
    }
  }
}

function applyRenderTargets(targets, rootEl, options, deps) {
  for (const target of targets) {
    if (!target.patchLocation) {
      console.warn("RemoteRenderer: target has no patchLocation");
      continue;
    }
    const sourceEl = findSourceElement(rootEl, target.querySelector);
    if (!sourceEl) {
      console.warn("RemoteRenderer: no valid element in fetched HTML");
      return;
    }
    transformRelativeKeys(sourceEl, target.patchLocation);
    applyPatch({
      target: {
        ...target,
        patchLocation: target.patchLocation
      },
      sourceEl: sourceEl,
      patchMethod: target.patchMethod ?? options.patchMethod ?? "replace",
      onDOMUpdated: deps.onDOMUpdated,
      domOps: deps.domOps
    });
    const patchLocationId = target.querySelector || target.patchLocation.id || "unknown";
    deps.hookManager?.emit(HookEvent.PARTIAL_RENDER, {
      src: options.src,
      patchLocation: patchLocationId,
      timestamp: Date.now()
    });
    _executeConnectedForPartials(target.patchLocation);
  }
}

function singlePatchLocation(options) {
  if (options.patchLocation) {
    return options.patchLocation;
  }
  if (options.targets?.length === 1) {
    return options.targets[0].patchLocation;
  }
  return void 0;
}

function recordRemoteHistory(options, mode, windowOps) {
  const element = singlePatchLocation(options);
  const partialName = element?.getAttribute("partial_name");
  const name = partialName ?? element?.id;
  if (!element || !name) {
    console.warn("RemoteRenderer: history skipped: the render needs one target with a partial_name or an id");
    return null;
  }
  const src = new URL(options.src, windowOps.getLocationOrigin());
  if (src.origin !== windowOps.getLocationOrigin()) {
    console.warn("RemoteRenderer: history skipped: src is not same-origin");
    return null;
  }
  const remote = remoteHistoryTarget(options, src.pathname + src.search, partialName ? "partial" : "id");
  return writePartialHistory({
    mode: mode,
    name: name,
    args: options.args,
    remote: remote
  }, windowOps);
}

function renderKeyFor(options, origin) {
  if (options.formData) {
    return void 0;
  }
  const src = new URL(options.src, origin);
  return remoteRenderKey(src.pathname + src.search, options.args);
}

function remoteHistoryTarget(options, src, by) {
  const firstTarget = options.targets?.[0];
  return {
    src: src,
    by: by,
    querySelector: options.querySelector ?? firstTarget?.querySelector,
    patchMethod: options.patchMethod ?? firstTarget?.patchMethod,
    childrenOnly: options.childrenOnly ?? firstTarget?.childrenOnly
  };
}

function claimTargets(inFlightRenders, targets, key) {
  const controller = new AbortController;
  const elements = targets.flatMap(target => target.patchLocation ? [ target.patchLocation ] : []);
  const shownBefore = /* @__PURE__ */ new Map;
  for (const element of elements) {
    inFlightRenders.get(element)?.abort(new DOMException("Superseded by a newer render", "AbortError"));
    inFlightRenders.set(element, controller);
    shownBefore.set(element, beginRemoteRender(element));
  }
  return {
    controller: controller,
    elements: elements,
    shownBefore: shownBefore,
    key: key
  };
}

function releaseTargets(inFlightRenders, claim, outcome) {
  for (const element of claim.elements) {
    if (inFlightRenders.get(element) !== claim.controller) {
      continue;
    }
    inFlightRenders.delete(element);
    settleRemoteRender(element, outcome === "patched" ? claim.key : claim.shownBefore.get(element));
  }
}

function wasSuperseded(signal) {
  return signal.aborted;
}

async function fetchAndPatch(ctx, options, fullUrl, targets, signal) {
  let fragment;
  try {
    fragment = await fetchFragment(fullUrl, options, ctx.fetchCtx, signal);
  } catch (error) {
    if (wasSuperseded(signal)) {
      return "superseded";
    }
    console.error("RemoteRenderer: network error:", error);
    return "failed";
  }
  if (wasSuperseded(signal)) {
    return "superseded";
  }
  if (fragment.kind !== "html") {
    return fragment.kind;
  }
  if (!fragment.html) {
    return "failed";
  }
  const parsedDoc = ctx.domOps.parseHTML(fragment.html);
  ctx.spriteSheetManager.merge(parsedDoc.getElementById("sprite"));
  processStyleBlocks(parsedDoc, ctx.domOps);
  await reloadCachedModules(parsedDoc, ctx.moduleLoader);
  if (wasSuperseded(signal)) {
    return "superseded";
  }
  const rootElement = parsedDoc.querySelector("#app") ?? parsedDoc.documentElement;
  applyRenderTargets(targets, rootElement, options, ctx.renderTargetDeps);
  return "patched";
}

function createRemoteRenderer(deps) {
  const {moduleLoader: moduleLoader, spriteSheetManager: spriteSheetManager, linkHeaderParser: linkHeaderParser, onDOMUpdated: onDOMUpdated, hookManager: hookManager} = deps;
  const domOps = deps.domOps ?? browserDOMOperations;
  const windowOps = deps.windowOps ?? browserWindowOperations;
  const http = deps.http ?? browserHTTPOperations;
  const runtimeVersionGate$1 = deps.runtimeVersionGate ?? runtimeVersionGate;
  const fetchCtx = {
    linkHeaderParser: linkHeaderParser,
    http: http,
    windowOps: windowOps,
    runtimeVersionGate: runtimeVersionGate$1
  };
  const renderTargetDeps = {
    onDOMUpdated: onDOMUpdated,
    domOps: domOps,
    hookManager: hookManager
  };
  const inFlightRenders = /* @__PURE__ */ new WeakMap;
  const patchCtx = {
    fetchCtx: fetchCtx,
    renderTargetDeps: renderTargetDeps,
    domOps: domOps,
    spriteSheetManager: spriteSheetManager,
    moduleLoader: moduleLoader
  };
  async function render(options) {
    const fullUrl = buildRemoteUrl(options.src, options.args ?? {});
    if (!isSameOriginUrl(fullUrl)) {
      console.error("RemoteRenderer: refusing cross-origin fragment:", fullUrl);
      return false;
    }
    const historyWrite = options.history ? recordRemoteHistory(options, options.history, windowOps) : null;
    const targets = buildTargetsList(options);
    const claim = claimTargets(inFlightRenders, targets, renderKeyFor(options, windowOps.getLocationOrigin()));
    let outcome = "failed";
    try {
      outcome = await fetchAndPatch(patchCtx, options, fullUrl, targets, claim.controller.signal);
    } finally {
      releaseTargets(inFlightRenders, claim, outcome);
    }
    if (outcome === "failed" && historyWrite) {
      undoPartialHistory(historyWrite, windowOps);
    }
    return outcome === "patched" || outcome === "superseded";
  }
  function patchPartial(htmlString, cssSelector) {
    const doc2 = domOps.parseHTML(htmlString);
    const newPartialEl = doc2.querySelector(cssSelector);
    if (!newPartialEl) {
      console.warn(`RemoteRenderer: patchPartial - no element found for selector ${cssSelector}`);
      reportDiagnostic({
        kind: "fragment-selector-not-found",
        name: cssSelector,
        source: "patchPartial"
      });
      return;
    }
    const currentEl = domOps.querySelector(cssSelector);
    if (!currentEl) {
      console.warn(`RemoteRenderer: patchPartial - no existing element found for selector ${cssSelector}`);
      reportDiagnostic({
        kind: "target-not-found",
        name: cssSelector,
        source: "patchPartial"
      });
      return;
    }
    currentEl.replaceChildren(parseWithPageCSPToken(newPartialEl.innerHTML, currentEl.ownerDocument));
    onDOMUpdated(currentEl);
    hookManager?.emit(HookEvent.PARTIAL_RENDER, {
      src: "inline",
      patchLocation: cssSelector,
      timestamp: Date.now()
    });
  }
  return {
    render: render,
    patchPartial: patchPartial
  };
}

function createModalManager(deps = {}) {
  const {hookManager: hookManager} = deps;
  return {
    async openIfAvailable(options) {
      const {selector: modalSelector, params: params = /* @__PURE__ */ new Map, title: modalTitle = "", message: modalMessage = "", cancelLabel: modalCancelLabel = "", confirmLabel: modalConfirmLabel = "", confirmAction: modalConfirmAction = "", triggerElement: triggerElement, fallbackEventName: fallbackEventName = "modal-not-found"} = options;
      const modalElem = document.querySelector(modalSelector);
      if (!modalElem) {
        console.warn(`ModalManager: Could not find modal "${modalSelector}". Falling back to dispatch event.`);
        reportDiagnostic({
          kind: "modal-not-found",
          name: modalSelector,
          source: "openModal"
        });
        triggerElement.dispatchEvent(new CustomEvent(fallbackEventName, {
          bubbles: true,
          composed: true
        }));
        return;
      }
      const modalId = modalElem.id || modalSelector;
      hookManager?.emit(HookEvent.MODAL_OPEN, {
        modalId: modalId,
        url: window.location.href,
        timestamp: Date.now()
      });
      const requestFn = modalElem.request;
      if (typeof requestFn === "function") {
        const confirmed = await requestFn({
          modal_title: modalTitle,
          message: modalMessage,
          cancel_label: modalCancelLabel,
          confirm_label: modalConfirmLabel,
          confirm_action: modalConfirmAction,
          params: Object.fromEntries(params.entries())
        });
        hookManager?.emit(HookEvent.MODAL_CLOSE, {
          modalId: modalId,
          timestamp: Date.now()
        });
        if (confirmed) {
          triggerElement.dispatchEvent(new CustomEvent("modal-confirmed", {
            detail: {},
            bubbles: true,
            composed: true
          }));
        } else {
          triggerElement.dispatchEvent(new CustomEvent("modal-cancelled", {
            detail: {},
            bubbles: true,
            composed: true
          }));
        }
      } else {
        console.warn(`ModalManager: The modal "${modalSelector}" does not have a request() function. Trying open...`);
        modalElem.setAttribute("open", "true");
      }
    }
  };
}

const FOCUSABLE_SELECTOR = "a[href], button, input, select, textarea, summary, [tabindex]";

const MAX_SHADOW_DEPTH = 32;

class TransitionClickReplay {
  constructor(transition, doc2, view) {
    this.transition = transition;
    this.doc = doc2;
    this.view = view;
    this.pending = null;
    this.delivered = false;
    this.settled = false;
    this.pressing = false;
    this.removed = false;
    this.onPointerDown = event => {
      if (!this.isLostToTransition(event)) {
        this.stopIfSettled();
        return;
      }
      this.pressing = true;
      this.transition.skipTransition();
    };
    this.onPointerCancel = () => {
      this.pressing = false;
      this.stopIfSettled();
    };
    this.onClick = event => {
      if (!this.isLostToTransition(event) || event.detail === 0) {
        this.stopIfSettled();
        return;
      }
      event.preventDefault();
      event.stopImmediatePropagation();
      this.pressing = false;
      if (this.pending === null && !this.delivered) {
        this.pending = captureClick(event);
      }
      this.transition.skipTransition();
      if (this.settled) {
        this.deliver();
      }
    };
  }
  start() {
    this.view.addEventListener("pointerdown", this.onPointerDown, true);
    this.view.addEventListener("pointercancel", this.onPointerCancel, true);
    this.view.addEventListener("click", this.onClick, true);
    void this.waitForEnd();
  }
  async waitForEnd() {
    await this.transition.finished.catch(() => void 0);
    this.settled = true;
    this.deliver();
  }
  isLostToTransition(event) {
    return event.target === this.doc.documentElement;
  }
  deliver() {
    const click = this.pending;
    this.pending = null;
    if (click !== null && !this.delivered) {
      this.delivered = true;
      dispatchClickAt(this.doc, this.view, click);
    }
    this.stopIfSettled();
  }
  stopIfSettled() {
    if (!this.settled || this.pressing || this.removed) {
      return;
    }
    this.removed = true;
    this.view.removeEventListener("pointerdown", this.onPointerDown, true);
    this.view.removeEventListener("pointercancel", this.onPointerCancel, true);
    this.view.removeEventListener("click", this.onClick, true);
  }
}

function replayClicksLostToTransition(transition, doc2 = document) {
  const view = doc2.defaultView;
  if (!view) {
    return;
  }
  new TransitionClickReplay(transition, doc2, view).start();
}

function captureClick(event) {
  return {
    clientX: event.clientX,
    clientY: event.clientY,
    screenX: event.screenX,
    screenY: event.screenY,
    button: event.button,
    ctrlKey: event.ctrlKey,
    shiftKey: event.shiftKey,
    altKey: event.altKey,
    metaKey: event.metaKey
  };
}

function dispatchClickAt(doc2, view, click) {
  if (!isInsideViewport(view, click)) {
    return;
  }
  const outerTarget = doc2.elementFromPoint(click.clientX, click.clientY);
  if (outerTarget === null || outerTarget === doc2.documentElement) {
    return;
  }
  const target = descendIntoShadowRoots(outerTarget, click);
  const focusable = target.closest(FOCUSABLE_SELECTOR);
  focusable?.focus({
    preventScroll: true
  });
  target.dispatchEvent(new MouseEvent("click", {
    ...click,
    bubbles: true,
    cancelable: true,
    composed: true,
    detail: 1
  }));
}

function descendIntoShadowRoots(outerTarget, click) {
  let target = outerTarget;
  for (let depth = 0; depth < MAX_SHADOW_DEPTH; depth++) {
    const inner = elementInsideShadowRoot(target, click);
    if (inner === null) {
      return target;
    }
    target = inner;
  }
  return target;
}

function elementInsideShadowRoot(host, click) {
  const shadowRoot = host.shadowRoot;
  if (shadowRoot === null || typeof shadowRoot.elementFromPoint !== "function") {
    return null;
  }
  const inner = shadowRoot.elementFromPoint(click.clientX, click.clientY);
  if (inner === null || inner === host) {
    return null;
  }
  return inner;
}

function isInsideViewport(view, click) {
  return click.clientX >= 0 && click.clientY >= 0 && click.clientX < view.innerWidth && click.clientY < view.innerHeight;
}

function registerPartialInstancesFromDOM(doc2) {
  const partials = doc2.querySelectorAll("[partial][partial_name], [partial][data-partial-name]");
  const pageContext = getGlobalPageContext();
  for (const el of partials) {
    const partialId = el.getAttribute("partial")?.trim().split(/\s+/)[0];
    const partialName = el.getAttribute("partial_name") ?? el.getAttribute("data-partial-name");
    if (partialId && partialName) {
      pageContext.registerPartialInstance(partialName, partialId);
    }
  }
}

const VIEW_TRANSITIONS_META_SELECTOR = 'meta[name="pk-view-transitions"]';

const CUSTOM_ELEMENT_DEFINITION_WAIT_MS = 300;

const globalHelperRegistry = createHelperRegistry();

function RegisterHelper(name, setupFunction) {
  globalHelperRegistry.register(name, setupFunction);
}

function getGlobalHelperRegistry() {
  return globalHelperRegistry;
}

function loadPageScripts(doc2) {
  const pageScriptMetas = doc2.querySelectorAll('meta[name="pk-script"]');
  for (const meta of pageScriptMetas) {
    const scriptUrl = meta.getAttribute("content");
    const partialName = meta.getAttribute("data-partial-name");
    if (scriptUrl) {
      void getGlobalPageContext().loadModule(scriptUrl, partialName ?? void 0).catch(err => {
        console.error("[PPFramework] Failed to load page script:", err);
      });
    }
  }
}

const loadedWidgetScripts = /* @__PURE__ */ new Set;

function loadWidgetScripts(doc2) {
  const metas = doc2.querySelectorAll('meta[name="pk-widget-script"]');
  if (metas.length === 0) {
    return;
  }
  let pendingCount = 0;
  function onScriptReady() {
    pendingCount--;
    if (pendingCount <= 0) {
      document.dispatchEvent(new Event("piko:widgetinit"));
    }
  }
  for (const meta of metas) {
    const src = meta.getAttribute("content");
    if (!src || loadedWidgetScripts.has(src)) {
      continue;
    }
    loadedWidgetScripts.add(src);
    pendingCount++;
    const script = document.createElement("script");
    script.src = src;
    script.async = true;
    script.defer = true;
    script.onload = onScriptReady;
    script.onerror = onScriptReady;
    document.head.appendChild(applyPageCSPToken(script));
  }
  if (pendingCount === 0) {
    document.dispatchEvent(new Event("piko:widgetinit"));
  }
}

const MAX_CALLS_BEFORE_INIT = 50;

function queueUntilInit(services, call) {
  if (services.callsBeforeInit.length >= MAX_CALLS_BEFORE_INIT) {
    throw new Error(`PPFramework: more than ${MAX_CALLS_BEFORE_INIT} calls were made before init(), so this call was dropped`);
  }
  services.callsBeforeInit.push(call);
}

function runCallsQueuedBeforeInit(services) {
  const calls = services.callsBeforeInit.splice(0);
  for (const call of calls) {
    call();
  }
}

function queueRemoteRender(services, instance, options) {
  return new Promise((resolve, reject) => {
    queueUntilInit(services, () => {
      instance.remoteRender(options).then(resolve).catch(reject);
    });
  });
}

function queuePatchPartial(services, instance, htmlString, cssSelector) {
  try {
    queueUntilInit(services, () => instance.patchPartial(htmlString, cssSelector));
  } catch (error) {
    console.error("[PPFramework] Failed to queue patchPartial until init()", error);
  }
}

function navigateWithFullPageLoad(targetUrl, options) {
  if (options.replaceHistory) {
    window.location.replace(targetUrl);
    return;
  }
  window.location.assign(targetUrl);
}

function scrollToAnchor(hash) {
  if (!hash || hash === "#") {
    return;
  }
  const elementId = hash.slice(1);
  const element = document.getElementById(elementId);
  if (element) {
    element.scrollIntoView({
      behavior: "instant",
      block: "start"
    });
  }
}

function handleScrollPosition(scrollOptions) {
  if (scrollOptions.restoreScrollY !== void 0) {
    window.scrollTo({
      top: scrollOptions.restoreScrollY,
      behavior: "instant"
    });
  } else if (scrollOptions.hash) {
    scrollToAnchor(scrollOptions.hash);
  } else {
    window.scrollTo({
      top: 0,
      behavior: "instant"
    });
  }
}

const DEFERRED_MANIFEST_ID = "piko-deferred-components";

function readDeferredManifest(island) {
  if (!island?.textContent) {
    return void 0;
  }
  try {
    const parsed = JSON.parse(island.textContent);
    return typeof parsed === "object" && parsed !== null ? parsed : void 0;
  } catch {
    return void 0;
  }
}

function mergeDeferredManifest(parsedDocument) {
  const incoming = readDeferredManifest(parsedDocument.getElementById(DEFERRED_MANIFEST_ID));
  if (!incoming?.components) {
    return;
  }
  const island = document.getElementById(DEFERRED_MANIFEST_ID);
  const current = readDeferredManifest(island);
  const merged = {
    schema: incoming.schema ?? current?.schema,
    components: {
      ...current?.components,
      ...incoming.components
    }
  };
  if (island) {
    island.textContent = JSON.stringify(merged);
    return;
  }
  const created = document.createElement("script");
  created.type = "application/json";
  created.id = DEFERRED_MANIFEST_ID;
  created.textContent = JSON.stringify(merged);
  document.head.appendChild(created);
}

function syncPageID(parsedDocument) {
  const pageID = parsedDocument.querySelector("[data-pageid]")?.getAttribute("data-pageid");
  if (pageID) {
    document.body.setAttribute("data-pageid", pageID);
  } else {
    document.body.removeAttribute("data-pageid");
  }
}

function performDOMUpdate(deps, parsedDocument, oldAppRoot, newAppRoot, scrollOptions) {
  _runPageCleanup();
  _endPageVisit();
  getGlobalPageContext().clear();
  if (scrollOptions.morph === "none") {
    oldAppRoot.replaceChildren(parseWithPageCSPToken(newAppRoot.innerHTML, oldAppRoot.ownerDocument));
  } else {
    fragmentMorpher(oldAppRoot, newAppRoot, {
      childrenOnly: true,
      getNodeKey: getNodeKey
    });
  }
  swapPageStyle(parsedDocument);
  syncPageID(parsedDocument);
  mergeDeferredManifest(parsedDocument);
  handleScrollPosition(scrollOptions);
  deps.bindDOM(oldAppRoot);
  const scriptsLoading = deps.moduleLoader.loadFromDocument(parsedDocument);
  loadPageScripts(parsedDocument);
  registerPartialInstancesFromDOM(parsedDocument);
  _executeConnectedForPartials(oldAppRoot);
  loadWidgetScripts(parsedDocument);
  const newTitle = parsedDocument.querySelector("title");
  if (newTitle) {
    document.title = (newTitle.textContent ?? "").trim();
  }
  return scriptsLoading;
}

function swapPageStyle(parsedDocument) {
  const newPageStyle = parsedDocument.querySelector("style[pk-page]");
  const oldPageStyle = document.head.querySelector("style[pk-page]");
  if (oldPageStyle) {
    oldPageStyle.remove();
  }
  if (newPageStyle) {
    const clonedStyle = newPageStyle.cloneNode(true);
    document.head.appendChild(applyPageCSPToken(clonedStyle));
  }
}

async function handlePageLoad(deps, parsedDocument, _targetUrl, scrollOptions) {
  const newSpriteSheet = parsedDocument.getElementById("sprite");
  deps.spriteSheetManager.merge(newSpriteSheet);
  const newAppRoot = parsedDocument.querySelector("#app");
  const oldAppRoot = document.querySelector("#app");
  if (!oldAppRoot || !newAppRoot) {
    return;
  }
  const domUpdateDeps = {
    bindDOM: deps.bindDOM,
    moduleLoader: deps.moduleLoader
  };
  const updateState = {
    applied: false
  };
  const applyUpdate = () => {
    if (updateState.applied) {
      return;
    }
    updateState.applied = true;
    updateState.scriptsLoading = performDOMUpdate(domUpdateDeps, parsedDocument, oldAppRoot, newAppRoot, scrollOptions);
  };
  if (!canAnimateNavigation(deps)) {
    applyUpdate();
    return;
  }
  try {
    await runUpdateInTransition(async () => {
      applyUpdate();
      await waitForCustomElementDefinitions(oldAppRoot, updateState.scriptsLoading, CUSTOM_ELEMENT_DEFINITION_WAIT_MS);
    });
  } catch (error) {
    if (updateState.applied) {
      throw error;
    }
    applyUpdate();
  }
}

async function waitForCustomElementDefinitions(root, scriptsLoading, timeoutMs) {
  if (typeof customElements === "undefined" || scriptsLoading === void 0) {
    return;
  }
  const pendingTags = /* @__PURE__ */ new Set;
  for (const element of root.querySelectorAll(":not(:defined)")) {
    const tagName = element.localName;
    if (tagName.includes("-")) {
      pendingTags.add(tagName);
    }
  }
  if (pendingTags.size === 0) {
    return;
  }
  let timer;
  const timeout2 = new Promise(resolve => {
    timer = setTimeout(resolve, timeoutMs);
  });
  const definitions = Promise.all([ ...pendingTags ].map(tagName => customElements.whenDefined(tagName)));
  await Promise.race([ definitions.then(() => void 0), scriptsLoading, timeout2 ]);
  clearTimeout(timer);
}

async function runUpdateInTransition(applyUpdate) {
  const transition = document.startViewTransition(applyUpdate);
  handleTransitionAnimation(transition);
  replayClicksLostToTransition(transition);
  await transition.updateCallbackDone;
}

function handleTransitionAnimation(transition) {
  transition.ready.catch(() => void 0);
  transition.finished.catch(() => void 0);
}

function canAnimateNavigation(deps) {
  return !deps.viewTransitionsOff && document.visibilityState !== "hidden" && "startViewTransition" in document && typeof document.startViewTransition === "function";
}

function viewTransitionsTurnedOff(doc2) {
  return doc2.head.querySelector(VIEW_TRANSITIONS_META_SELECTOR) !== null;
}

function initFrameworkServices(services, options, instance) {
  services.globalConfig = options;
  services.loader = createLoaderUI({
    colour: options.loaderColour ?? "#29e"
  });
  services.errorDisplay = createErrorDisplay();
  services.networkStatus = createNetworkStatus({
    hookManager: services.hookManager
  });
  services.a11yAnnouncer = createA11yAnnouncer();
  services.formStateManager = createFormStateManager({
    hookManager: services.hookManager
  });
  services.fetchClient = createFetchClient();
  const bindDOM = root => {
    services.domBinder?.bind(root);
    services.syncPartialManager?.bind(root);
  };
  registerDOMUpdater(bindDOM);
  const remoteRenderer = createRemoteRenderer({
    moduleLoader: services.moduleLoader,
    spriteSheetManager: services.spriteSheetManager,
    linkHeaderParser: services.linkHeaderParser,
    onDOMUpdated: bindDOM,
    hookManager: services.hookManager
  });
  services.remoteRenderer = remoteRenderer;
  const pageLoadDeps = {
    spriteSheetManager: services.spriteSheetManager,
    bindDOM: bindDOM,
    moduleLoader: services.moduleLoader,
    viewTransitionsOff: viewTransitionsTurnedOff(document)
  };
  services.router = createRouter({
    fetchClient: services.fetchClient,
    loader: services.loader,
    errorDisplay: services.errorDisplay,
    onPageLoad: (doc2, url, scroll) => handlePageLoad(pageLoadDeps, doc2, url, scroll),
    hookManager: services.hookManager,
    formStateManager: services.formStateManager,
    a11yAnnouncer: services.a11yAnnouncer,
    restorePartialHistory: createPartialHistoryRestorer(renderOptions => remoteRenderer.render(renderOptions))
  });
  services.router.setConfig({
    beforeNavigate: options.beforeNavigate,
    afterNavigate: options.afterNavigate
  });
  services.domBinder = createDOMBinder(services.helperRegistry, {
    onNavigate: (url, _event, linkOptions) => {
      void instance.navigateTo(url, void 0, {
        morph: linkOptions.morph
      });
    },
    onOpenModal: opts => {
      void services.modalManager.openIfAvailable({
        selector: opts.selector,
        params: opts.params,
        title: opts.title,
        message: opts.message,
        cancelLabel: opts.cancelLabel,
        confirmLabel: opts.confirmLabel,
        confirmAction: opts.confirmAction,
        triggerElement: opts.element
      });
    }
  });
  services.syncPartialManager = createSyncPartialManager({
    onRemoteRender: renderOptions => instance.remoteRender(renderOptions)
  });
}

function initFrameworkDOM(services) {
  services.spriteSheetManager.ensureExists();
  initModuleLoaderFromPage(services.moduleLoader);
  loadPageScripts(document);
  loadWidgetScripts(document);
  registerPartialInstancesFromDOM(document);
  _executeConnectedForPartials(document);
  const appRoot = document.querySelector("#app");
  if (appRoot) {
    services.domBinder?.bind(appRoot);
    services.syncPartialManager?.bind(appRoot);
  }
  services.formStateManager?.scanAndTrackForms();
  services.hookManager.processQueue();
  const hookManager = services.hookManager;
  registerDiagnosticEmitter(payload => hookManager.emit(HookEvent.DIAGNOSTIC, payload));
  services.hookManager.emit(HookEvent.FRAMEWORK_READY, {
    version: "1.0.0",
    loadTime: performance.now(),
    timestamp: Date.now()
  });
  services.hookManager.emit(HookEvent.PAGE_VIEW, {
    url: window.location.href,
    title: document.title,
    referrer: document.referrer,
    isInitialLoad: true,
    timestamp: Date.now()
  });
}

function createInitialServices() {
  const hookManager = createHookManager();
  return {
    hookManager: hookManager,
    spriteSheetManager: createSpriteSheetManager(),
    moduleLoader: createModuleLoader(),
    linkHeaderParser: createLinkHeaderParser(),
    modalManager: createModalManager({
      hookManager: hookManager
    }),
    helperRegistry: globalHelperRegistry,
    networkStatus: null,
    a11yAnnouncer: null,
    formStateManager: null,
    loader: null,
    errorDisplay: null,
    fetchClient: null,
    router: null,
    remoteRenderer: null,
    domBinder: null,
    syncPartialManager: null,
    globalConfig: {},
    moduleConfigCache: null,
    callsBeforeInit: []
  };
}

function buildFrameworkInstance(services) {
  const instance = {
    get loadedModuleScripts() {
      return services.moduleLoader.getLoadedModules();
    },
    get navigating() {
      return services.router?.isNavigating() ?? false;
    },
    set navigating(_value) {},
    get loaderElement() {
      return document.getElementById("ppf-loader-bar");
    },
    set loaderElement(_value) {},
    get currentAbortController() {
      return services.fetchClient?.getController() ?? null;
    },
    set currentAbortController(_value) {},
    get globalConfig() {
      return services.globalConfig;
    },
    set globalConfig(value) {
      services.globalConfig = value;
      services.router?.setConfig({
        beforeNavigate: value.beforeNavigate,
        afterNavigate: value.afterNavigate
      });
    },
    hooks: services.hookManager.api,
    emitHook: services.hookManager.emit,
    registerHelper: services.helperRegistry.register.bind(services.helperRegistry),
    get isOnline() {
      return services.networkStatus?.isOnline ?? navigator.onLine;
    },
    getModuleConfig: moduleName => getModuleConfig(services, moduleName),
    init(options = {}) {
      initFrameworkServices(services, options, instance);
      initFrameworkDOM(services);
      runCallsQueuedBeforeInit(services);
    },
    async navigateTo(targetUrl, evt, options = {}) {
      if (!services.router) {
        navigateWithFullPageLoad(targetUrl, options);
        return;
      }
      return services.router.navigateTo(targetUrl, evt, options);
    },
    async remoteRender(options) {
      if (!services.remoteRenderer) {
        return queueRemoteRender(services, instance, options);
      }
      await services.remoteRenderer.render(options);
    },
    dispatchAction: (actionName, element, event) => {
      dispatchActionImpl(actionName, element, event);
    },
    buildRemoteUrl: buildRemoteUrl,
    addFragmentQuery: addFragmentQuery,
    isSameDomain: isSameDomain,
    assetSrc: (src, moduleName) => resolveAssetSrc(src, moduleName),
    createLoaderIndicator(color) {
      if (services.loader) {
        services.loader.destroy();
      }
      services.loader = createLoaderUI({
        colour: color
      });
    },
    toggleLoader(isVisible) {
      if (!services.loader) {
        return;
      }
      if (isVisible) {
        services.loader.show();
      } else {
        services.loader.hide();
      }
    },
    updateProgressBar(percentValue) {
      services.loader?.setProgress(percentValue);
    },
    displayError(message) {
      services.errorDisplay?.show(message);
    },
    loadModuleScripts(doc2) {
      void services.moduleLoader.loadFromDocument(doc2);
    },
    patchPartial(htmlString, cssSelector) {
      if (!services.remoteRenderer) {
        queuePatchPartial(services, instance, htmlString, cssSelector);
        return;
      }
      services.remoteRenderer.patchPartial(htmlString, cssSelector);
    },
    async openModalIfAvailable(options) {
      return services.modalManager.openIfAvailable(options);
    },
    executeHelper: (event, actionString, element) => {
      executeHelperImpl(event, actionString, element);
    },
    executeServerHelper(name, args, triggerElement, event) {
      const stringArgs = args.map(a => String(a));
      void services.helperRegistry.execute(name, triggerElement, event, stringArgs);
    }
  };
  return instance;
}

function createPPFramework() {
  const services = createInitialServices();
  return buildFrameworkInstance(services);
}

function getModuleConfig(services, moduleName) {
  if (services.moduleConfigCache === null) {
    const configEl = document.getElementById("pk-module-config");
    if (configEl?.textContent) {
      try {
        services.moduleConfigCache = JSON.parse(configEl.textContent);
      } catch {
        console.error("[PPFramework] Failed to parse module config JSON");
        services.moduleConfigCache = {};
      }
    } else {
      services.moduleConfigCache = {};
    }
  }
  return services.moduleConfigCache[moduleName] ?? null;
}

function dispatchActionImpl(actionName, element, event) {
  if (element.tagName === "FORM" || element.type === "submit") {
    event?.preventDefault();
  }
  const actionFn = getActionFunction(actionName);
  if (actionFn) {
    const form = element.closest("form");
    let formData2;
    if (form) {
      const fd = new FormData(form);
      formData2 = {};
      for (const [key, value] of fd.entries()) {
        formData2[key] = value;
      }
    }
    const args = formData2 ? [ formData2 ] : [];
    const result = actionFn(...args);
    handleAction(result, element, event).catch(err => {
      console.error(`[PPFramework] dispatchAction failed for "${actionName}":`, err);
    });
    return;
  }
  console.error(`[PPFramework] Action function "${actionName}" not found in registry.`);
  reportDiagnostic({
    kind: "action-not-found",
    name: actionName,
    source: "dispatchAction"
  });
}

function executeHelperImpl(event, actionString, element) {
  event.preventDefault();
  const match = actionString.match(/(\w+)(?:\((.*)\))?/);
  if (!match) {
    console.warn(`PPFramework: Could not parse helper action string: "${actionString}"`);
    return;
  }
  const helperName = match[1];
  const paramsStr = match[2] ?? "";
  const args = paramsStr.split(",").map(p => p.trim()).filter(p => p);
  void globalHelperRegistry.execute(helperName, element, event, args);
}

function resolveAssetSrc(src, moduleName) {
  if (!src || src.startsWith("http://") || src.startsWith("https://") || src.startsWith("data:") || src.startsWith("/")) {
    return src;
  }
  let resolvedSrc = src;
  if (src.startsWith("@/") && moduleName) {
    resolvedSrc = `${moduleName}/${src.slice(2)}`;
  }
  return `/_piko/assets/${resolvedSrc}`;
}

const PPFramework = createPPFramework();

document.addEventListener("DOMContentLoaded", () => {});

const findForm = (element, helperName, formSelector) => {
  if (formSelector) {
    const form = document.querySelector(formSelector);
    if (!form) {
      console.error(`PPFramework Helper '${helperName}' failed: Could not find any form matching the selector "${formSelector}".`, {
        triggeringElement: element
      });
      return null;
    }
    return form;
  }
  const parentForm = element.closest("form");
  if (!parentForm) {
    console.warn(`helpers.${helperName}() was used without a selector, but no parent form could be found.`, {
      triggeringElement: element
    });
    return null;
  }
  return parentForm;
};

const submitFormHelper = (element, _event, ...args) => {
  const formSelector = args[0];
  const form = findForm(element, "submitForm", formSelector);
  if (form) {
    requestSubmitFrom(form, element);
  }
};

const resetFormHelper = (element, _event, ...args) => {
  const formSelector = args[0];
  const form = findForm(element, "resetForm", formSelector);
  form?.reset();
};

RegisterHelper("submitForm", submitFormHelper);

RegisterHelper("submitModalForm", submitFormHelper);

RegisterHelper("resetForm", resetFormHelper);

const redirectHelper = (_element, _event, ...args) => {
  const url = args[0];
  const replace = args[1] === "true";
  if (!url) {
    console.error("The 'redirect' helper requires a URL string as its first argument.");
    return;
  }
  queueMicrotask(() => {
    if (replace) {
      window.location.replace(url);
    } else {
      window.location.assign(url);
    }
  });
};

RegisterHelper("redirect", redirectHelper);

const emitEventHelper = (element, _event, ...args) => {
  const eventName = args[0];
  if (!eventName || typeof eventName !== "string") {
    console.error("The 'emitEvent' helper requires a non-empty event name string as its first argument.", {
      triggeringElement: element
    });
    return;
  }
  const finalOptions = {
    bubbles: true,
    composed: true,
    detail: args[1]
  };
  element.dispatchEvent(new CustomEvent(eventName, finalOptions));
};

RegisterHelper("emitEvent", emitEventHelper);

const dispatchEventHelper = (_element, _event, ...args) => {
  const eventName = args[0];
  if (!eventName) {
    console.error("The 'dispatchEvent' helper requires an event name as its first argument.");
    return;
  }
  window.dispatchEvent(new CustomEvent(eventName));
};

RegisterHelper("dispatchEvent", dispatchEventHelper);

capturePageCSPToken(document);

_initCleanupObserver();

PPFramework.init();

piko._markReady();

export { ActionBuilder, _createPKContext, _createPagePKContext, createRefs as _createRefs, _currentPageVisit, _initCleanupObserver, _registerLifecycle, _runPageCleanup, batch, batchWith, bus, createActionBuilder, getGlobalPageContext, piko, registerActionFunction };
//# sourceMappingURL=ppframework.core.es.js.map
