const behaviourRegistry = {};

function registerBehaviour(name, setupFunction) {
  if (behaviourRegistry[name]) {
    console.warn(`PPBehaviour: Overwriting already registered behaviour "${name}".`);
  }
  behaviourRegistry[name] = setupFunction;
}

function getBehaviour(name) {
  return behaviourRegistry[name];
}

function createUpdateFormState(component, internals) {
  let lastReportedValue;
  return () => {
    const value = component.state?.value ?? null;
    internals.setFormValue(value);
    const customValidityFn = component.customValidity;
    if (typeof customValidityFn === "function") {
      const result = customValidityFn();
      if (result) {
        internals.setValidity(result.validity, result.message, result.anchor);
      } else {
        internals.setValidity({});
      }
    } else {
      const nativeInputRef = component.refs.nativeInput;
      const nativeEl = nativeInputRef ?? component.shadowRoot?.querySelector("input, select, textarea");
      if (nativeEl) {
        internals.setValidity(nativeEl.validity, nativeEl.validationMessage || "Please validate", nativeEl);
      } else {
        internals.setValidity({});
      }
    }
    if (value !== lastReportedValue) {
      lastReportedValue = value;
      component.dispatchEvent(new Event("input", {
        bubbles: true,
        composed: true
      }));
    }
  };
}

function defineFormProperties(component, internals) {
  Object.defineProperties(component, {
    form: {
      get: () => internals.form,
      enumerable: true
    },
    validity: {
      get: () => internals.validity,
      enumerable: true
    },
    validationMessage: {
      get: () => internals.validationMessage,
      enumerable: true
    },
    willValidate: {
      get: () => internals.willValidate,
      enumerable: true
    },
    name: {
      get: () => component.getAttribute("name"),
      enumerable: true
    },
    type: {
      get: () => component.localName,
      enumerable: true
    },
    labels: {
      get: () => internals.labels,
      enumerable: true
    }
  });
  component.checkValidity = () => internals.checkValidity();
  component.reportValidity = () => internals.reportValidity();
}

const formAssociatedBehaviour = component => {
  const internals = component.internals;
  if (!internals) {
    console.error(`Form behaviour enabled on ${component.tagName}, but 'internals' was not attached. Ensure the compiler is setting 'static formAssociated = true' on the component class.`);
    return;
  }
  const updateFormState = createUpdateFormState(component, internals);
  component._updateFormState = updateFormState;
  component.onUpdated(changedProps => {
    if (changedProps.has("value") || changedProps.has("required") || changedProps.has("pattern") || changedProps.has("min") || changedProps.has("max")) {
      updateFormState();
    }
  });
  component.onConnected(updateFormState);
  component.onAfterRender(updateFormState);
  defineFormProperties(component, internals);
};

registerBehaviour("form", formAssociatedBehaviour);

const animationBehaviour = component => {
  const setup = window.__piko_animation;
  if (!setup) {
    console.warn(`Animation behaviour enabled on ${component.tagName}, but the animation extension is not loaded. Ensure the compiler is adding the extension import.`);
    return;
  }
  setup(component);
};

registerBehaviour("animation", animationBehaviour);

const runtimeKey = /* @__PURE__ */ Symbol.for("piko.debug.trace.runtime/1");

const runtimes = globalThis;

const traceRuntime = runtimes[runtimeKey] ??= {
  active: void 0
};

const HIGH_SURROGATE_START = 55296;

const HIGH_SURROGATE_END = 56319;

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

function debugMark(name, detail) {
  debugTracer()?.recordSpan(name, 0, detail);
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

function debugDOM(kind, count = 1) {
  debugTracer()?.countDOM(kind, count);
}

function debugDOMSpan(component) {
  return debugTracer()?.beginDOM(component);
}

const MAX_STATE_NODES = 128;

const MAX_STATE_KEYS = 64;

const MAX_STATE_DEPTH = 3;

const MAX_STATE_STRING = 256;

const MAX_STATE_KEY = 128;

function copyPrimitive(walk, input) {
  if (typeof input === "string") {
    if (input.length > MAX_STATE_STRING) {
      walk.truncated = true;
    }
    return truncateText(input, MAX_STATE_STRING);
  }
  if (input === null || input === void 0 || typeof input === "number" || typeof input === "boolean") {
    return input;
  }
  return `[${typeof input}]`;
}

function copyObject(walk, input, depth) {
  const result = /* @__PURE__ */ Object.create(null);
  const keys = Object.getOwnPropertyNames(input);
  if (keys.length > MAX_STATE_KEYS) {
    walk.truncated = true;
  }
  for (const key of keys.slice(0, MAX_STATE_KEYS)) {
    if (walk.budget <= 0) {
      walk.truncated = true;
      break;
    }
    const descriptor = Object.getOwnPropertyDescriptor(input, key);
    result[truncateText(key, MAX_STATE_KEY)] = descriptor && "value" in descriptor ? visitValue(walk, descriptor.value, depth + 1) : "[accessor]";
  }
  return result;
}

function visitValue(walk, input, depth) {
  if (--walk.budget < 0) {
    walk.truncated = true;
    return "[budget]";
  }
  if (input === null || typeof input !== "object") {
    return copyPrimitive(walk, input);
  }
  if (walk.seen.has(input)) {
    return "[circular]";
  }
  if (depth >= MAX_STATE_DEPTH) {
    walk.truncated = true;
    return "[object]";
  }
  walk.seen.add(input);
  try {
    return copyObject(walk, input, depth);
  } catch {
    return "[uninspectable]";
  }
}

function snapshotState(value) {
  const walk = {
    budget: MAX_STATE_NODES,
    truncated: false,
    seen: /* @__PURE__ */ new WeakSet
  };
  const state = visitValue(walk, value, 0);
  return {
    schema: "piko.component-state/1",
    state: state,
    truncated: walk.truncated,
    limits: {
      nodes: MAX_STATE_NODES,
      keys: MAX_STATE_KEYS,
      depth: MAX_STATE_DEPTH,
      string: MAX_STATE_STRING
    },
    getters_executed: false
  };
}

const arrayMutatorMethods = [ "push", "pop", "shift", "unshift", "splice", "sort", "reverse" ];

const REACTIVE_RAW = /* @__PURE__ */ Symbol.for("piko.reactivity.rawTarget");

function toRaw(value) {
  if (value === null || typeof value !== "object") {
    return value;
  }
  const raw = value[REACTIVE_RAW];
  return raw === void 0 ? value : raw;
}

function makeReactive(target, context, parentProp) {
  if (typeof target !== "object" || target === null) {
    return target;
  }
  if (target instanceof Node || isNonReactiveBuiltin(target)) {
    return target;
  }
  if (Array.isArray(target)) {
    return createArrayProxy(target, context, parentProp);
  }
  return createObjectProxy(target, context);
}

function isNonReactiveBuiltin(value) {
  return value instanceof Date || value instanceof RegExp || value instanceof Map || value instanceof Set || value instanceof WeakMap || value instanceof WeakSet || value instanceof Promise;
}

function mustReturnRawValue(target, prop) {
  const descriptor = Object.getOwnPropertyDescriptor(target, prop);
  return descriptor?.configurable === false && descriptor.writable === false;
}

function createArrayProxy(arr, context, parentProp) {
  return new Proxy(arr, {
    get(target, prop, receiver) {
      if (prop === REACTIVE_RAW) {
        return target;
      }
      const value = Reflect.get(target, prop, receiver);
      if (typeof prop === "string" && arrayMutatorMethods.includes(prop) && typeof value === "function") {
        return function(...args) {
          const result = value.apply(target, args);
          if (context?.changedPropsSet && parentProp) {
            context.changedPropsSet.add(parentProp);
          }
          if (context?.scheduleRender) {
            debugMark("reactive.change", prop);
            context.scheduleRender();
          }
          return result;
        };
      }
      if (typeof value === "object" && value !== null && !(value instanceof Node)) {
        if (mustReturnRawValue(target, prop)) {
          return value;
        }
        return makeReactive(value, context, parentProp);
      }
      return value;
    },
    set(target, prop, value) {
      target[prop] = value;
      if (context?.changedPropsSet && parentProp) {
        context.changedPropsSet.add(parentProp);
      }
      if (context?.scheduleRender) {
        debugMark("reactive.change", typeof prop === "string" ? prop : parentProp);
        context.scheduleRender();
      }
      return true;
    }
  });
}

function createObjectProxy(target, context) {
  return new Proxy(target, {
    get(proxyTarget, prop, receiver) {
      if (prop === REACTIVE_RAW) {
        return proxyTarget;
      }
      const value = Reflect.get(proxyTarget, prop, receiver);
      if (typeof value === "object" && value !== null && !(value instanceof Node)) {
        if (mustReturnRawValue(proxyTarget, prop)) {
          return value;
        }
        const propKey = typeof prop === "string" ? prop : String(prop);
        return makeReactive(value, context, propKey);
      }
      return value;
    },
    set(proxyTarget, prop, value) {
      const oldVal = proxyTarget[prop];
      if (oldVal === value && typeof value !== "object") {
        return true;
      }
      proxyTarget[prop] = value;
      if (context?.changedPropsSet && typeof prop === "string") {
        context.changedPropsSet.add(prop);
      }
      if (context?.scheduleRender) {
        debugMark("reactive.change", typeof prop === "string" ? prop : void 0);
        context.scheduleRender();
      }
      return true;
    }
  });
}

function getPiko() {
  return window.piko;
}

const dom = {
  ws(id) {
    return dom.txt(" ", id, {
      _isWhitespace: true
    });
  },
  txt(content, id, props = null) {
    const finalProps = {
      ...props ?? {}
    };
    return {
      _type: "text",
      text: String(content ?? ""),
      props: finalProps,
      children: null,
      key: id
    };
  },
  html(content, id) {
    return {
      _type: "element",
      tag: "div",
      props: {},
      children: null,
      html: content,
      key: id
    };
  },
  cmt(content, id, props = null) {
    const finalProps = {
      ...props ?? {}
    };
    return {
      _type: "comment",
      text: String(content ?? ""),
      props: finalProps,
      children: null,
      key: id
    };
  },
  el(tag, id, props = {}, children = [], html) {
    const finalProps = {
      ...props
    };
    const childArray = normaliseChildren(children);
    const node = {
      _type: "element",
      tag: tag,
      props: finalProps,
      children: childArray,
      key: id
    };
    if (html != null) {
      node.html = html;
    }
    return node;
  },
  frag(id, children = [], props = {}) {
    const finalProps = {
      ...props
    };
    const childArray = normaliseChildren(children);
    return {
      _type: "fragment",
      props: finalProps,
      children: childArray,
      key: id
    };
  },
  resolveTag(tag) {
    const s = String(tag ?? "");
    if (s === "") {
      console.warn("<piko:element> resolved to an empty tag name, falling back to <div>");
      return "div";
    }
    if (rejectedPikoElementTargets[s]) {
      console.warn(`<piko:element> cannot target '${s}', falling back to <div>`);
      return "div";
    }
    if (pikoTagMap[s]) {
      return pikoTagMap[s];
    }
    return s;
  },
  pikoEl(rawTag, id, props = {}, children = [], moduleName = "", html) {
    const tag = dom.resolveTag(rawTag);
    const finalProps = {
      ...props
    };
    const rawTagStr = String(rawTag ?? "");
    const pikoNs = getPiko();
    if (pikoLinkTags[rawTagStr]) {
      finalProps["piko:a"] = "";
      const href = String(finalProps["href"] ?? "");
      if (href && pikoNs?.nav) {
        finalProps["onClick"] = e => {
          pikoNs.nav.navigateTo(href, e);
        };
      }
    }
    if (pikoAssetTags[rawTagStr] && typeof finalProps["src"] === "string" && pikoNs?.assets) {
      finalProps["src"] = pikoNs.assets.resolve(finalProps["src"], moduleName || void 0);
    }
    return dom.el(tag, id, finalProps, children, html);
  }
};

const rejectedPikoElementTargets = {
  "piko:partial": true,
  "piko:slot": true,
  "piko:element": true
};

const pikoTagMap = {
  "piko:a": "a",
  "piko:img": "img",
  "piko:svg": "piko-svg-inline",
  "piko:picture": "picture",
  "piko:video": "video"
};

const pikoLinkTags = {
  "piko:a": true
};

const pikoAssetTags = {
  "piko:img": true,
  "piko:svg": true,
  "piko:picture": true,
  "piko:video": true
};

function normaliseChildren(children) {
  if (children == null) {
    return [];
  }
  if (Array.isArray(children)) {
    return children.flat(Infinity).filter(isDef);
  }
  return [ children ].filter(isDef);
}

function isDef(x) {
  return x != null;
}

function isUndef(x) {
  return x === void 0 || x === null;
}

function isVNodeHidden(vnode) {
  if (vnode.props && Object.prototype.hasOwnProperty.call(vnode.props, "_c")) {
    return !vnode.props._c;
  }
  return false;
}

function areSameVNode(vnode1, vnode2) {
  return vnode1.key === vnode2.key && vnode1._type === vnode2._type && vnode1.tag === vnode2.tag;
}

function createKeyToOldIdxMap(children, beginIndex, endIndex) {
  const map = /* @__PURE__ */ new Map;
  for (let i = beginIndex; i <= endIndex; i++) {
    const childVNode = children[i];
    if (childVNode?.key != null) {
      map.set(childVNode.key, i);
    }
  }
  return map;
}

function getHiddenNodeType(vnode) {
  return vnode._type === "fragment" ? "fragment" : "node";
}

const RESERVED_PROPS = [ "_k", "_c", "_s", "_memo", "_model", "class", "_class", "style", "_style" ];

function isReservedProp(propName) {
  return RESERVED_PROPS.includes(propName);
}

function parseClassData(value) {
  let classes = "";
  if (typeof value === "string" && value) {
    classes += ` ${value}`;
  } else if (Array.isArray(value)) {
    for (const item of value) {
      const nestedClass = parseClassData(item);
      if (nestedClass) {
        classes += ` ${nestedClass}`;
      }
    }
  } else if (typeof value === "object" && value !== null) {
    const objValue = value;
    for (const key in objValue) {
      if (Object.prototype.hasOwnProperty.call(objValue, key) && objValue[key]) {
        classes += ` ${key}`;
      }
    }
  }
  return classes.trim();
}

function parseStyleData(styleValue) {
  if (!styleValue) {
    return "";
  }
  if (typeof styleValue === "string") {
    return styleValue;
  }
  if (typeof styleValue === "object") {
    const entries = Object.entries(styleValue).filter(([, value]) => value != null);
    if (entries.length === 0) {
      return "";
    }
    return `${entries.map(([key, value]) => {
      const cssKey = key.replace(/([A-Z])/g, "-$1").toLowerCase();
      return `${cssKey}: ${value}`;
    }).join("; ")};`;
  }
  return "";
}

function combineClasses(staticClass, dynamicClass) {
  const sClass = staticClass.trim();
  const dClass = dynamicClass.trim();
  if (!sClass && !dClass) {
    return "";
  }
  if (!sClass) {
    return dClass;
  }
  if (!dClass) {
    return sClass;
  }
  return `${sClass} ${dClass}`;
}

function combineStyles(staticStyle, dynamicStyle) {
  const sStyle = staticStyle.replace(/;+\s*$/, "").trim();
  const dStyle = dynamicStyle.replace(/^;+|;+\s*$/g, "").trim();
  if (!sStyle && !dStyle) {
    return "";
  }
  if (!sStyle) {
    return `${dStyle};`;
  }
  if (!dStyle) {
    return `${sStyle};`;
  }
  return `${sStyle}; ${dStyle};`;
}

const SVG_NS = "http://www.w3.org/2000/svg";

const FOREIGN_OBJECT_TAG = "foreignobject";

const elementReplacements = /* @__PURE__ */ new WeakMap;

function registerElementReplacement(originalElement, replacementElement, options) {
  const entry = {
    element: replacementElement
  };
  if (options?.watchProps && originalElement instanceof Element) {
    entry.watchedProps = options.watchProps;
    entry.watchedValues = {};
    for (const prop of options.watchProps) {
      entry.watchedValues[prop] = originalElement.getAttribute(prop);
    }
  }
  elementReplacements.set(originalElement, entry);
}

function replaceElementWithTracking(originalElement, replacementElement, options) {
  registerElementReplacement(originalElement, replacementElement, options);
  originalElement.replaceWith(replacementElement);
}

function hasWatchedPropsChanged(entry, newProps) {
  if (!entry.watchedProps || !entry.watchedValues) {
    return false;
  }
  for (const prop of entry.watchedProps) {
    const oldValue = entry.watchedValues[prop];
    const newValue = newProps?.[prop];
    if (oldValue !== newValue) {
      return true;
    }
  }
  return false;
}

const RANDOM_KEY_RADIX = 36;

const RANDOM_KEY_SLICE = 2;

const PREFIX_PE_LENGTH = 3;

const PREFIX_ON_LENGTH = 2;

function patchSameFragment(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs) {
  const newIsHidden = isVNodeHidden(newVNode);
  const oldIsHidden = isVNodeHidden(oldVNode);
  newVNode.elm = oldElm;
  if (newIsHidden) {
    patchHiddenFragment(oldVNode, newVNode, oldElm, oldIsHidden, parentElement, nextSiblingNode, refs);
  } else if (oldIsHidden && oldElm?.nodeType === Node.COMMENT_NODE) {
    parentElement.replaceChild(createElm(newVNode, refs, isSvgParent(parentElement)), oldElm);
    debugDOM("replaceChild");
    newVNode.elm = void 0;
  } else if (!oldIsHidden) {
    updateChildren(parentElement, oldVNode.children ?? [], newVNode.children ?? [], refs, nextSiblingNode);
    newVNode.elm = void 0;
  } else {
    removeVNode(oldVNode, parentElement, refs);
    parentElement.insertBefore(createElm(newVNode, refs, isSvgParent(parentElement)), nextSiblingNode);
    debugDOM("insertBefore");
    newVNode.elm = void 0;
  }
}

function patchElementWithReplacement(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs) {
  const entry = elementReplacements.get(oldElm);
  if (entry?.element.parentNode === parentElement) {
    if (hasWatchedPropsChanged(entry, newVNode.props)) {
      parentElement.removeChild(entry.element);
      debugDOM("removeChild");
      clearElmRefsRecursive(oldVNode, refs);
      parentElement.insertBefore(createElm(newVNode, refs, isSvgParent(parentElement)), nextSiblingNode);
      debugDOM("insertBefore");
    } else {
      newVNode.elm = entry.element;
    }
  } else {
    clearElmRefsRecursive(oldVNode, refs);
    parentElement.insertBefore(createElm(newVNode, refs, isSvgParent(parentElement)), nextSiblingNode);
    debugDOM("insertBefore");
  }
}

function patchSameVNode(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs) {
  newVNode.elm = oldElm;
  if (isVNodeHidden(newVNode)) {
    patchHiddenElement(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs);
    return;
  }
  if (oldElm?.nodeType === Node.COMMENT_NODE) {
    const newContent = createElm(newVNode, refs, isSvgParent(parentElement));
    if (oldElm.parentNode === parentElement) {
      parentElement.replaceChild(newContent, oldElm);
      debugDOM("replaceChild");
    } else {
      parentElement.insertBefore(newContent, nextSiblingNode);
      debugDOM("insertBefore");
    }
    return;
  }
  if (oldElm?.parentNode === parentElement) {
    patchVNode(oldElm, oldVNode, newVNode, refs);
    return;
  }
  if (oldElm) {
    patchElementWithReplacement(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs);
    return;
  }
  parentElement.insertBefore(createElm(newVNode, refs, isSvgParent(parentElement)), nextSiblingNode);
  debugDOM("insertBefore");
}

function patch(oldVNode, newVNode, refs, parentElement, nextSiblingNode) {
  if (newVNode == null) {
    if (oldVNode != null) {
      removeVNode(oldVNode, parentElement, refs);
    }
    return;
  }
  if (oldVNode === newVNode) {
    return;
  }
  const oldElm = oldVNode?.elm;
  if (newVNode._type === "fragment") {
    if (oldVNode?._type === "fragment" && oldVNode.key === newVNode.key) {
      patchSameFragment(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs);
    } else {
      if (oldVNode) {
        removeVNode(oldVNode, parentElement, refs);
      }
      const newIsHidden = isVNodeHidden(newVNode);
      const newContent = createElm(newVNode, refs, isSvgParent(parentElement));
      parentElement.insertBefore(newContent, nextSiblingNode);
      debugDOM("insertBefore");
      newVNode.elm = newIsHidden ? newContent : void 0;
    }
    return;
  }
  if (oldVNode && areSameVNode(oldVNode, newVNode)) {
    patchSameVNode(oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs);
  } else {
    if (oldVNode) {
      removeVNode(oldVNode, parentElement, refs);
    }
    parentElement.insertBefore(createElm(newVNode, refs, isSvgParent(parentElement)), nextSiblingNode);
    debugDOM("insertBefore");
  }
}

function patchHiddenFragment(oldVNode, newVNode, oldElm, oldIsHidden, parentElement, nextSiblingNode, refs) {
  if (!oldIsHidden) {
    removeVNode(oldVNode, parentElement, refs);
    const placeholder = createElm(newVNode, refs, isSvgParent(parentElement));
    parentElement.insertBefore(placeholder, nextSiblingNode);
    debugDOM("insertBefore");
    newVNode.elm = placeholder;
  } else if (oldElm?.nodeType === Node.COMMENT_NODE) {
    const message = `hidden fragment _k=${newVNode.key ?? `err-H2H`}`;
    if (oldElm.nodeValue !== message) {
      oldElm.nodeValue = message;
      debugDOM("nodeValue");
    }
  } else {
    if (oldElm?.parentNode === parentElement) {
      parentElement.removeChild(oldElm);
      debugDOM("removeChild");
    }
    clearElmRefsRecursive(oldVNode, refs);
    const placeholder = createElm(newVNode, refs, isSvgParent(parentElement));
    parentElement.insertBefore(placeholder, nextSiblingNode);
    debugDOM("insertBefore");
    newVNode.elm = placeholder;
  }
}

function patchHiddenElement(_oldVNode, newVNode, oldElm, parentElement, nextSiblingNode, refs) {
  if (oldElm && oldElm.nodeType !== Node.COMMENT_NODE) {
    const placeholder = createElm(newVNode, refs, isSvgParent(parentElement));
    if (oldElm.parentNode === parentElement) {
      parentElement.replaceChild(placeholder, oldElm);
      debugDOM("replaceChild");
    } else {
      parentElement.insertBefore(placeholder, nextSiblingNode);
      debugDOM("insertBefore");
    }
    newVNode.elm = placeholder;
  } else if (oldElm?.nodeType === Node.COMMENT_NODE) {
    const message = `hidden node _k=${newVNode.key ?? `err-elemH2H`}`;
    if (oldElm.nodeValue !== message) {
      oldElm.nodeValue = message;
      debugDOM("nodeValue");
    }
  } else if (!oldElm) {
    const placeholder = createElm(newVNode, refs, isSvgParent(parentElement));
    parentElement.insertBefore(placeholder, nextSiblingNode);
    debugDOM("insertBefore");
    newVNode.elm = placeholder;
  }
}

function createElm(vnode, refs, isSvg) {
  if (isVNodeHidden(vnode)) {
    vnode.elm = document.createComment(`hidden ${getHiddenNodeType(vnode)} _k=${vnode.key ?? `err-no-key-hidden-${Math.random().toString(RANDOM_KEY_RADIX).slice(RANDOM_KEY_SLICE)}`}`);
    return vnode.elm;
  }
  switch (vnode._type) {
   case "text":
    vnode.elm = document.createTextNode(vnode.text ?? "");
    return vnode.elm;

   case "comment":
    vnode.elm = document.createComment(vnode.text ?? "");
    return vnode.elm;

   case "fragment":
    {
      const fragmentDoc = document.createDocumentFragment();
      if (vnode.children) {
        for (const child of vnode.children) {
          fragmentDoc.appendChild(createElm(child, refs, isSvg));
          debugDOM("appendChild");
        }
      }
      return fragmentDoc;
    }

   case "element":
    return createElementNode(vnode, refs, isSvg);

   default:
    vnode.elm = document.createTextNode("");
    return vnode.elm;
  }
}

function createElementNode(elVNode, refs, isSvg) {
  const tagIsSvg = elVNode.tag === "svg";
  const inSvg = isSvg === true || tagIsSvg === true;
  const elementNode = inSvg ? document.createElementNS(SVG_NS, elVNode.tag) : document.createElement(elVNode.tag);
  elVNode.elm = elementNode;
  patchProps(elementNode, {}, elVNode.props ?? {}, refs);
  const childSvg = inSvg && elVNode.tag.toLowerCase() !== FOREIGN_OBJECT_TAG;
  if (elVNode.html != null) {
    elementNode.innerHTML = elVNode.html;
  } else if (elVNode.children) {
    for (const child of elVNode.children) {
      elementNode.appendChild(createElm(child, refs, childSvg));
      debugDOM("appendChild");
    }
  }
  syncSelectValue(elementNode, elVNode.props);
  return elementNode;
}

function clearElmRefsRecursive(vnode, refs) {
  if (!vnode) {
    return;
  }
  if (vnode.children) {
    for (const child of vnode.children) {
      clearElmRefsRecursive(child, refs);
    }
  }
  if (refs && vnode.props?._ref && typeof vnode.props._ref === "string") {
    const refKey = vnode.props._ref;
    if (refs[refKey] === vnode.elm) {
      delete refs[refKey];
    }
  }
  vnode.elm = void 0;
}

function removeVNode(vnodeToRemove, parentElement, refs = null) {
  if (!vnodeToRemove) {
    return;
  }
  if (vnodeToRemove._type === "fragment" && !isVNodeHidden(vnodeToRemove)) {
    if (vnodeToRemove.children) {
      for (const child of vnodeToRemove.children) {
        removeVNode(child, parentElement, refs);
      }
    }
  } else if (vnodeToRemove.elm?.parentNode === parentElement) {
    parentElement.removeChild(vnodeToRemove.elm);
    debugDOM("removeChild");
  }
  clearElmRefsRecursive(vnodeToRemove, refs);
}

function addVNodes(parentElement, referenceNode, vnodesToAdd, startIndex, endIndex, refs) {
  for (let i = startIndex; i <= endIndex; i++) {
    const childVNode = vnodesToAdd[i];
    if (childVNode) {
      const createdDomMaterial = createElm(childVNode, refs, isSvgParent(parentElement));
      parentElement.insertBefore(createdDomMaterial, referenceNode);
      debugDOM("insertBefore");
      if (childVNode._type === "fragment" && !isVNodeHidden(childVNode)) {
        childVNode.elm = void 0;
      }
    }
  }
}

function getFirstDomElementRecursive(vnode) {
  if (!vnode) {
    return null;
  }
  if (vnode.elm && vnode.elm.nodeType !== Node.DOCUMENT_FRAGMENT_NODE) {
    return vnode.elm;
  }
  if (vnode._type !== "fragment" || isVNodeHidden(vnode) || !vnode.children) {
    return null;
  }
  for (const child of vnode.children) {
    const firstChildDom = getFirstDomElementRecursive(child);
    if (firstChildDom) {
      return firstChildDom;
    }
  }
  return null;
}

function patchElementVNode(domElement, oldVNode, newVNode, refs) {
  if (domElement.nodeType === Node.COMMENT_NODE && !isVNodeHidden(newVNode)) {
    console.error("PPElement Error: patchVNode attempting to patch a comment as a visible element.", {
      oldVNode: oldVNode,
      newVNode: newVNode,
      domElement: domElement
    });
    return;
  }
  if (canSkipPatchByMemo(oldVNode, newVNode)) {
    newVNode.children = oldVNode.children;
    return;
  }
  patchProps(domElement, oldVNode.props ?? {}, newVNode.props ?? {}, refs);
  if (newVNode.html != null) {
    if (oldVNode.children && oldVNode.children.length > 0) {
      domElement.textContent = "";
      debugDOM("textContent");
    }
    if (oldVNode.html !== newVNode.html) {
      domElement.innerHTML = newVNode.html;
    }
  } else {
    const oldChildren = oldVNode.children ?? [];
    const newChildren = newVNode.children ?? [];
    if (oldChildren.length > 0 || newChildren.length > 0) {
      updateChildren(domElement, oldChildren, newChildren, refs, null);
    }
  }
  syncSelectValue(domElement, newVNode.props);
}

function patchVNode(domElement, oldVNode, newVNode, refs) {
  newVNode.elm = domElement;
  if (oldVNode === newVNode) {
    return;
  }
  if (isVNodeHidden(newVNode) && newVNode._type !== "comment") {
    if (domElement.nodeType === Node.COMMENT_NODE) {
      const message = `hidden node _k=${newVNode.key ?? "no-key"}`;
      if (domElement.nodeValue !== message) {
        domElement.nodeValue = message;
        debugDOM("nodeValue");
      }
    }
    return;
  }
  if (newVNode._type === "text") {
    if (oldVNode.text !== newVNode.text) {
      domElement.nodeValue = newVNode.text ?? "";
      debugDOM("nodeValue");
    }
  } else if (newVNode._type === "comment") {
    if (oldVNode.text !== newVNode.text) {
      domElement.nodeValue = newVNode.text ?? "";
      debugDOM("nodeValue");
    }
  } else if (newVNode._type === "element") {
    patchElementVNode(domElement, oldVNode, newVNode, refs);
  }
}

function patchAndRelocateToEnd(oldVNode, newVNode, nextOldSibling, oldEndVNode, refs, parentElement, overallInsertBeforeNode) {
  const nextOldSiblingElm = getFirstDomElementRecursive(nextOldSibling);
  patch(oldVNode, newVNode, refs, parentElement, nextOldSiblingElm ?? overallInsertBeforeNode);
  const domToMove = newVNode.elm ?? getFirstDomElementRecursive(newVNode);
  const referenceForMove = getFirstDomElementRecursive(oldEndVNode)?.nextSibling ?? overallInsertBeforeNode;
  if (domToMove) {
    parentElement.insertBefore(domToMove, referenceForMove);
    debugDOM("insertBefore");
  }
}

function patchAndRelocateToStart(oldVNode, newVNode, oldStartVNode, refs, parentElement, overallInsertBeforeNode) {
  const referenceForPatch = getFirstDomElementRecursive(oldStartVNode);
  patch(oldVNode, newVNode, refs, parentElement, referenceForPatch ?? overallInsertBeforeNode);
  const domToMove = newVNode.elm ?? getFirstDomElementRecursive(newVNode);
  if (domToMove) {
    parentElement.insertBefore(domToMove, referenceForPatch ?? overallInsertBeforeNode);
    debugDOM("insertBefore");
  }
}

function removeRemainingOldChildren(oldChildren, startIdx, endIdx, parentElement, refs) {
  for (let i = startIdx; i <= endIdx; i++) {
    const child = oldChildren[i];
    if (child) {
      removeVNode(child, parentElement, refs);
    }
  }
}

function addRemainingNewChildren(newChildren, startIdx, endIdx, parentElement, refs, overallInsertBeforeNode) {
  const insertRef = getFirstDomElementRecursive(newChildren[endIdx + 1]) ?? overallInsertBeforeNode;
  addVNodes(parentElement, insertRef, newChildren, startIdx, endIdx, refs);
}

function resolveKeyedChild(oldChildren, oldKeyToIdxMap, newStartVNode, oldStartVNode, refs, parentElement, overallInsertBeforeNode) {
  const idxInOld = newStartVNode.key != null ? oldKeyToIdxMap.get(newStartVNode.key) : void 0;
  const referenceForInsert = getFirstDomElementRecursive(oldStartVNode);
  if (isUndef(idxInOld)) {
    patch(null, newStartVNode, refs, parentElement, referenceForInsert ?? overallInsertBeforeNode);
    return;
  }
  const vnodeToMove = oldChildren[idxInOld];
  if (vnodeToMove && areSameVNode(vnodeToMove, newStartVNode)) {
    patch(vnodeToMove, newStartVNode, refs, parentElement, referenceForInsert ?? overallInsertBeforeNode);
    oldChildren[idxInOld] = void 0;
    const domToActuallyMove = newStartVNode.elm ?? getFirstDomElementRecursive(newStartVNode);
    if (domToActuallyMove && referenceForInsert !== domToActuallyMove) {
      parentElement.insertBefore(domToActuallyMove, referenceForInsert ?? overallInsertBeforeNode);
      debugDOM("insertBefore");
    }
    return;
  }
  patch(null, newStartVNode, refs, parentElement, referenceForInsert ?? overallInsertBeforeNode);
  if (vnodeToMove) {
    removeVNode(vnodeToMove, parentElement, refs);
  }
}

function updateChildren(parentElement, oldChildren, newChildren, refs, overallInsertBeforeNode) {
  let oldStartIdx = 0, newStartIdx = 0;
  let oldEndIdx = oldChildren.length - 1;
  let newEndIdx = newChildren.length - 1;
  let oldStartVNode = oldChildren[0];
  let oldEndVNode = oldChildren[oldEndIdx];
  let newStartVNode = newChildren[0];
  let newEndVNode = newChildren[newEndIdx];
  let oldKeyToIdxMap;
  while (oldStartIdx <= oldEndIdx && newStartIdx <= newEndIdx) {
    if (isUndef(oldStartVNode)) {
      oldStartVNode = oldChildren[++oldStartIdx];
      continue;
    }
    if (isUndef(oldEndVNode)) {
      oldEndVNode = oldChildren[--oldEndIdx];
      continue;
    }
    if (isUndef(newStartVNode)) {
      newStartVNode = newChildren[++newStartIdx];
      continue;
    }
    if (isUndef(newEndVNode)) {
      newEndVNode = newChildren[--newEndIdx];
      continue;
    }
    if (areSameVNode(oldStartVNode, newStartVNode)) {
      const ref = getFirstDomElementRecursive(oldChildren[oldStartIdx + 1]);
      patch(oldStartVNode, newStartVNode, refs, parentElement, ref ?? overallInsertBeforeNode);
      oldStartVNode = oldChildren[++oldStartIdx];
      newStartVNode = newChildren[++newStartIdx];
    } else if (areSameVNode(oldEndVNode, newEndVNode)) {
      patch(oldEndVNode, newEndVNode, refs, parentElement, overallInsertBeforeNode);
      oldEndVNode = oldChildren[--oldEndIdx];
      newEndVNode = newChildren[--newEndIdx];
    } else if (areSameVNode(oldStartVNode, newEndVNode)) {
      patchAndRelocateToEnd(oldStartVNode, newEndVNode, oldChildren[oldStartIdx + 1], oldEndVNode, refs, parentElement, overallInsertBeforeNode);
      oldStartVNode = oldChildren[++oldStartIdx];
      newEndVNode = newChildren[--newEndIdx];
    } else if (areSameVNode(oldEndVNode, newStartVNode)) {
      patchAndRelocateToStart(oldEndVNode, newStartVNode, oldStartVNode, refs, parentElement, overallInsertBeforeNode);
      oldEndVNode = oldChildren[--oldEndIdx];
      newStartVNode = newChildren[++newStartIdx];
    } else {
      oldKeyToIdxMap ??= createKeyToOldIdxMap(oldChildren, oldStartIdx, oldEndIdx);
      resolveKeyedChild(oldChildren, oldKeyToIdxMap, newStartVNode, oldStartVNode, refs, parentElement, overallInsertBeforeNode);
      newStartVNode = newChildren[++newStartIdx];
    }
  }
  if (oldStartIdx <= oldEndIdx) {
    removeRemainingOldChildren(oldChildren, oldStartIdx, oldEndIdx, parentElement, refs);
  } else if (newStartIdx <= newEndIdx) {
    addRemainingNewChildren(newChildren, newStartIdx, newEndIdx, parentElement, refs, overallInsertBeforeNode);
  }
}

function canSkipPatchByMemo(oldVNode, newVNode) {
  const oldMemo = oldVNode.props ? oldVNode.props["_memo"] : void 0;
  const newMemo = newVNode.props ? newVNode.props["_memo"] : void 0;
  return oldMemo !== void 0 && newMemo !== void 0 && memoDependenciesEqual(oldMemo, newMemo);
}

function memoDependenciesEqual(a, b) {
  if (toRaw(a) === toRaw(b)) {
    return true;
  }
  if (Array.isArray(a) && Array.isArray(b) && a.length === b.length) {
    for (let i = 0; i < a.length; i++) {
      if (toRaw(a[i]) !== toRaw(b[i])) {
        return false;
      }
    }
    return true;
  }
  return false;
}

function removeStaleEventListener(htmlElement, propName, newProps) {
  if (propName in newProps) {
    return;
  }
  const isCustom = propName.startsWith("pe:");
  const parsed = parseEventPropKey(propName, isCustom ? PREFIX_PE_LENGTH : PREFIX_ON_LENGTH);
  setManagedListener(htmlElement, eventPropNamespace(propName), parsed.eventName, void 0, parsed.listenerOptions);
}

function removeStaleProps(htmlElement, oldProps, newProps, refs) {
  for (const propName in oldProps) {
    if (propName in newProps && oldProps[propName] === newProps[propName]) {
      continue;
    }
    if (propName.startsWith("?")) {
      if (!(propName in newProps)) {
        setBooleanAttribute(htmlElement, propName.slice(1), false);
      }
    } else if (propName.startsWith("on") || propName.startsWith("pe:")) {
      removeStaleEventListener(htmlElement, propName, newProps);
    } else if (propName === "_ref" && refs && oldProps[propName] && refs[oldProps[propName]] === htmlElement) {
      delete refs[oldProps[propName]];
    } else if (!isReservedProp(propName)) {
      htmlElement.removeAttribute(propName);
      debugDOM("removeAttribute");
    }
  }
}

function syncSelectValue(element, props) {
  if (element.tagName !== "SELECT" || !props || !("value" in props)) {
    return;
  }
  const select = element;
  if (!select.multiple || !Array.isArray(props.value)) {
    applyAttributeValue(select, "value", props.value);
    return;
  }
  const selected = new Set(props.value.map(String));
  for (const option of Array.from(select.options)) {
    const included = selected.has(option.value);
    if (option.selected !== included) {
      option.selected = included;
    }
  }
}

function isControlledProp(propName, props) {
  return propName === "value" || propName === "?checked" && props._model === true;
}

function setBooleanAttribute(element, name, enabled) {
  if (element.hasAttribute(name) !== enabled) {
    element.toggleAttribute(name, enabled);
    debugDOM(enabled ? "setAttribute" : "removeAttribute");
  }
  if (name === "checked" && element.tagName === "INPUT") {
    const input = element;
    if (input.checked !== enabled) {
      input.checked = enabled;
      debugDOM("checked");
    }
  }
}

function clearFormValue(control) {
  if (control instanceof HTMLSelectElement) {
    if (control.selectedIndex !== -1) {
      control.selectedIndex = -1;
    }
    return;
  }
  if (control.value !== "") {
    control.value = "";
  }
}

function applyAttributeValue(htmlElement, propName, newValue) {
  const formValue = propName === "value" && (htmlElement.tagName === "INPUT" || htmlElement.tagName === "TEXTAREA" || htmlElement.tagName === "SELECT");
  if (newValue == null || newValue === false) {
    htmlElement.removeAttribute(propName);
    if (formValue) {
      clearFormValue(htmlElement);
    }
    debugDOM("removeAttribute");
    return;
  }
  if (formValue) {
    if (htmlElement.value !== String(newValue)) {
      htmlElement.value = String(newValue);
      debugDOM("value");
    }
    return;
  }
  if (typeof newValue === "object") {
    try {
      const serialised = JSON.stringify(newValue);
      if (htmlElement.getAttribute(propName) === serialised) {
        return;
      }
      htmlElement.setAttribute(propName, serialised);
      debugDOM("setAttribute");
    } catch (error) {
      console.warn("[renderer] Failed to JSON.stringify prop, falling back to String():", {
        propName: propName,
        value: newValue,
        error: error
      });
      htmlElement.setAttribute(propName, String(newValue));
      debugDOM("setAttribute");
    }
    return;
  }
  const text = String(newValue);
  if (htmlElement.getAttribute(propName) === text) {
    return;
  }
  htmlElement.setAttribute(propName, text);
  debugDOM("setAttribute");
}

function applyPropValue(htmlElement, propName, oldValue, newValue, refs) {
  if (propName.startsWith("?")) {
    setBooleanAttribute(htmlElement, propName.slice(1), !!newValue);
    return;
  }
  if (propName.startsWith("on") || propName.startsWith("pe:")) {
    const isCustom = propName.startsWith("pe:");
    const parsed = parseEventPropKey(propName, isCustom ? PREFIX_PE_LENGTH : PREFIX_ON_LENGTH);
    setManagedListener(htmlElement, eventPropNamespace(propName), parsed.eventName, newValue, parsed.listenerOptions);
    return;
  }
  if (propName === "_ref") {
    if (!refs) {
      return;
    }
    if (oldValue && refs[oldValue] === htmlElement) {
      delete refs[oldValue];
    }
    if (newValue && typeof newValue === "string") {
      refs[newValue] = htmlElement;
    }
    return;
  }
  applyAttributeValue(htmlElement, propName, newValue);
}

function applyNewProps(htmlElement, oldProps, newProps, refs) {
  for (const propName in newProps) {
    const newValue = newProps[propName];
    const oldValue = oldProps[propName];
    if (isReservedProp(propName)) {
      continue;
    }
    if (propName === "value" && htmlElement.tagName === "SELECT") {
      continue;
    }
    if (newValue === oldValue && !isControlledProp(propName, newProps)) {
      continue;
    }
    applyPropValue(htmlElement, propName, oldValue, newValue, refs);
  }
}

function reconcileClassAttribute(htmlElement, newProps) {
  const staticClassValue = newProps.class ?? "";
  const dynamicClassValue = newProps._class ?? null;
  const finalClass = combineClasses(staticClassValue, parseClassData(dynamicClassValue));
  if (finalClass.trim()) {
    if (htmlElement.getAttribute("class") !== finalClass.trim()) {
      htmlElement.setAttribute("class", finalClass.trim());
      debugDOM("setAttribute");
    }
  } else {
    htmlElement.removeAttribute("class");
    debugDOM("removeAttribute");
  }
}

const appliedStyles = /* @__PURE__ */ new WeakMap;

function showsBoundStyle(htmlElement, boundStyle) {
  const applied = appliedStyles.get(htmlElement);
  return applied?.bound === boundStyle && applied.serialised === htmlElement.getAttribute("style");
}

function reconcileStyleAttribute(htmlElement, newProps) {
  const staticStyleValue = newProps.style ?? "";
  const dynamicStyleValue = newProps._style ?? null;
  const boundStyle = combineStyles(staticStyleValue, parseStyleData(dynamicStyleValue)).trim();
  if (!boundStyle) {
    appliedStyles.delete(htmlElement);
    htmlElement.removeAttribute("style");
    debugDOM("removeAttribute");
    return;
  }
  if (showsBoundStyle(htmlElement, boundStyle)) {
    return;
  }
  htmlElement.style.cssText = boundStyle;
  debugDOM("setAttribute");
  appliedStyles.set(htmlElement, {
    bound: boundStyle,
    serialised: htmlElement.getAttribute("style")
  });
}

function applyVisibility(htmlElement, newProps) {
  const shouldShow = newProps._s !== false;
  if (!shouldShow) {
    if (htmlElement.style.display !== "none") {
      htmlElement.style.display = "none";
    }
  } else if (htmlElement.style.display === "none") {
    htmlElement.style.display = "";
    if (htmlElement.getAttribute("style") === "") {
      htmlElement.removeAttribute("style");
    }
  }
}

function patchProps(htmlElement, oldProps, newProps, refs) {
  if (!htmlElement) {
    console.error("PPElement Error: patchProps called with undefined htmlElement.", {
      oldProps: oldProps,
      newProps: newProps
    });
    return;
  }
  removeStaleProps(htmlElement, oldProps, newProps, refs);
  applyNewProps(htmlElement, oldProps, newProps, refs);
  if ("class" in newProps || "_class" in newProps || "class" in oldProps || "_class" in oldProps) {
    reconcileClassAttribute(htmlElement, newProps);
  }
  if ("style" in newProps || "_style" in newProps || "style" in oldProps || "_style" in oldProps) {
    reconcileStyleAttribute(htmlElement, newProps);
  }
  applyVisibility(htmlElement, newProps);
}

function parseEventPropKey(propName, prefixLen) {
  const raw = propName.slice(prefixLen);
  const delimiterIndex = raw.indexOf("$");
  if (delimiterIndex === -1) {
    return {
      eventName: raw.toLowerCase()
    };
  }
  const eventName = raw.slice(0, delimiterIndex).toLowerCase();
  const opts = {};
  for (const s of raw.slice(delimiterIndex + 1).split("$")) {
    if (s === "capture") {
      opts.capture = true;
    }
    if (s === "passive") {
      opts.passive = true;
    }
  }
  return {
    eventName: eventName,
    listenerOptions: opts
  };
}

const MANAGED_LISTENERS = /* @__PURE__ */ Symbol("pikoManagedListeners");

function eventPropNamespace(propName) {
  return propName.startsWith("pe:") ? "pe" : "on";
}

function effectiveListenerOptions(eventName, listenerOptions) {
  const options = {
    ...listenerOptions
  };
  if ((eventName === "focus" || eventName === "blur") && options.capture === void 0) {
    options.capture = true;
  }
  return options;
}

function invokeManagedHandler(handler, htmlElement, event) {
  if (typeof handler !== "function") {
    return;
  }
  try {
    handler.call(htmlElement, event);
  } catch (error) {
    queueMicrotask(() => {
      throw error;
    });
  }
}

function setManagedListener(htmlElement, namespace, eventName, handler, listenerOptions) {
  const options = effectiveListenerOptions(eventName, listenerOptions);
  const flags = `${options.capture ? "c" : ""}${options.once ? "o" : ""}${options.passive ? "p" : ""}`;
  const key = `${namespace}|${eventName}|${flags}`;
  const host = htmlElement;
  let map = host[MANAGED_LISTENERS];
  if (!handler) {
    const entry2 = map ? map.get(key) : void 0;
    if (entry2 && map) {
      htmlElement.removeEventListener(eventName, entry2.dispatch, entry2.options);
      map.delete(key);
    }
    return;
  }
  if (!map) {
    map = /* @__PURE__ */ new Map;
    host[MANAGED_LISTENERS] = map;
  }
  const existing = map.get(key);
  if (existing) {
    existing.handler = handler;
    return;
  }
  const entries = map;
  const entry = {
    handler: handler,
    options: options,
    dispatch(e) {
      if (entry.options.once) {
        entries.delete(key);
      }
      const current = entry.handler;
      if (Array.isArray(current)) {
        for (const fn of current) {
          invokeManagedHandler(fn, htmlElement, e);
        }
        return;
      }
      invokeManagedHandler(current, htmlElement, e);
    }
  };
  map.set(key, entry);
  htmlElement.addEventListener(eventName, entry.dispatch, options);
}

function isSvgParent(parent) {
  return parent instanceof Element && parent.namespaceURI === SVG_NS && parent.localName.toLowerCase() !== FOREIGN_OBJECT_TAG;
}

function propertyToAttributeName(propertyName) {
  return propertyName.replace(/[A-Z]/g, match => `-${match.toLowerCase()}`);
}

function propertyNameWords(propertyName) {
  return propertyName.replace(/([a-z0-9])([A-Z])/g, "$1-$2").split(/[-_]+/).filter(word => word !== "").map(word => word.toLowerCase());
}

function attributeNamesForProperty(propertyName) {
  const words = propertyNameWords(propertyName);
  return [ .../* @__PURE__ */ new Set([ propertyToAttributeName(propertyName), propertyName.toLowerCase(), words.join("-"), words.join("_"), words.join("") ]) ];
}

function buildAttributeLookup(propTypes) {
  const names = /* @__PURE__ */ new Map;
  const owners = /* @__PURE__ */ new Map;
  for (const propName in propTypes) {
    for (const alias of attributeNamesForProperty(propName).slice(1)) {
      const aliasOwners = owners.get(alias) ?? [];
      if (!aliasOwners.includes(propName)) {
        aliasOwners.push(propName);
      }
      owners.set(alias, aliasOwners);
      names.set(alias, propName);
    }
  }
  for (const [alias, aliasOwners] of owners) {
    if (aliasOwners.length > 1) {
      names.delete(alias);
    }
  }
  for (const propName in propTypes) {
    names.set(propertyToAttributeName(propName), propName);
  }
  return names;
}

function attributeToPropertyNameFn(attributeName, lookup) {
  return lookup.get(attributeName) ?? lookup.get(attributeName.toLowerCase()) ?? attributeName.replace(/-([a-z])/g, (_match, letter) => letter.toUpperCase());
}

function shouldReflectProperty(propertyName, propDef) {
  if (!propDef) {
    return false;
  }
  if (propDef.reflectToAttribute === true) {
    return true;
  }
  if (propDef.reflectToAttribute === false) {
    return false;
  }
  if (propertyName.startsWith("_")) {
    return false;
  }
  return propDef.type === "string" || propDef.type === "number" || propDef.type === "boolean";
}

function createPropTypeRegistry(options) {
  const propTypes = options.propTypes ?? {};
  const attributeLookup = buildAttributeLookup(propTypes);
  return {
    get(propertyName) {
      return propTypes[propertyName];
    },
    getPropertyNames() {
      return Object.keys(propTypes);
    },
    deriveObservedAttributes() {
      const attributesToObserve = [];
      for (const propName in propTypes) {
        const propDef = propTypes[propName];
        if (shouldReflectProperty(propName, propDef)) {
          attributesToObserve.push(...attributeNamesForProperty(propName).filter(name => attributeLookup.get(name) === propName));
        }
      }
      return attributesToObserve;
    },
    getDefaultValue(propertyName) {
      const propDef = propTypes[propertyName];
      if (propDef?.default === void 0) {
        return void 0;
      }
      return typeof propDef.default === "function" ? propDef.default() : propDef.default;
    },
    shouldReflect(propertyName) {
      return shouldReflectProperty(propertyName, propTypes[propertyName]);
    },
    propertyToAttributeName: propertyToAttributeName,
    attributeToPropertyName(attributeName) {
      return attributeToPropertyNameFn(attributeName, attributeLookup);
    }
  };
}

function createStateManager(options) {
  let context;
  const changedPropsSet = /* @__PURE__ */ new Set;
  return {
    getState() {
      return context?.state;
    },
    setState(partialState) {
      if (!context?.state) {
        console.warn(`PPElement ${options.tagName}: setState called before state was initialised.`);
        return;
      }
      Object.assign(context.state, partialState);
    },
    getContext() {
      return context;
    },
    setContext(ctx) {
      context = ctx;
    },
    hasState() {
      return context?.state !== void 0;
    },
    getChangedProps() {
      return changedPropsSet;
    },
    clearChangedProps() {
      const copy = new Set(changedPropsSet);
      changedPropsSet.clear();
      return copy;
    },
    recordChange(propertyName) {
      changedPropsSet.add(propertyName);
    }
  };
}

function createFormAssociation(options) {
  let internals;
  if (options.formAssociated) {
    internals = options.host.attachInternals();
  }
  return {
    getInternals() {
      return internals;
    },
    isFormAssociated() {
      return options.formAssociated;
    }
  };
}

function createBehaviourApplicator(options) {
  const {host: host, enabledBehaviours: enabledBehaviours, getBehaviour: getBehaviour2} = options;
  return {
    applyBehaviours() {
      for (const behaviourName of enabledBehaviours) {
        const setupFunction = getBehaviour2(behaviourName);
        if (setupFunction) {
          setupFunction(host);
        } else {
          console.warn(`PPElement: Unknown behaviour "${behaviourName}" enabled for ${host.tagName}.`);
        }
      }
    }
  };
}

const RESET_CSS = `*, *::before, *::after { margin:0; padding:0; box-sizing:border-box; } :host { display: block; }`;

function createShadowDOMService(options) {
  const {host: host, componentCSS: componentCSS, mode: mode = "open", delegatesFocus: delegatesFocus = false} = options;
  return {
    ensureShadowRoot() {
      if (host.shadowRoot) {
        return host.shadowRoot;
      }
      const shadow = host.attachShadow({
        mode: mode,
        delegatesFocus: delegatesFocus,
        serializable: true
      });
      const cspToken = readPageCSPToken(host.ownerDocument);
      shadow.appendChild(createStyleElement(RESET_CSS, cspToken));
      if (typeof componentCSS === "string" && componentCSS.trim()) {
        shadow.appendChild(createStyleElement(componentCSS, cspToken));
      }
      return shadow;
    },
    getShadowRoot() {
      return host.shadowRoot;
    },
    hasShadowRoot() {
      return host.shadowRoot !== null;
    }
  };
}

const capturedPageTokens = /* @__PURE__ */ new WeakMap;

function readTokenFromScripts(doc) {
  const script = doc.querySelector("script[nonce]");
  if (!script) {
    return "";
  }
  const token = script.nonce ?? "";
  if (token !== "") {
    return token;
  }
  return script.getAttribute("nonce") ?? "";
}

function capturePageCSPToken(doc = document) {
  capturedPageTokens.set(doc, readTokenFromScripts(doc));
}

function readPageCSPToken(doc) {
  return capturedPageTokens.get(doc) ?? readTokenFromScripts(doc);
}

function createStyleElement(css, cspToken) {
  const style = document.createElement("style");
  if (cspToken !== "") {
    style.nonce = cspToken;
  }
  style.textContent = css;
  return style;
}

function buildSlotSelector(slotName) {
  return slotName ? `slot[name="${slotName}"]` : `slot:not([name])`;
}

function createSlotManager(options) {
  const {getShadowRoot: getShadowRoot, tagName: tagName} = options;
  const pendingListeners = [];
  const MAX_ATTACH_ATTEMPTS = 5;
  function doAttach(shadowRoot, slotName, callback) {
    const selector = buildSlotSelector(slotName);
    const slotElement = shadowRoot.querySelector(selector);
    if (!slotElement) {
      return false;
    }
    const handleSlotChange = () => {
      callback(slotElement.assignedElements({
        flatten: true
      }));
    };
    slotElement.addEventListener("slotchange", handleSlotChange);
    handleSlotChange();
    return true;
  }
  function requeue(slotName, callback, attempts) {
    if (attempts >= MAX_ATTACH_ATTEMPTS) {
      console.warn(`PPElement: Slot "${buildSlotSelector(slotName)}" not found in ${tagName} for attaching listener.`);
      return;
    }
    pendingListeners.push({
      slotName: slotName,
      callback: callback,
      attempts: attempts
    });
  }
  return {
    getSlottedElements(slotName = "") {
      const shadowRoot = getShadowRoot();
      if (!shadowRoot) {
        return [];
      }
      const selector = buildSlotSelector(slotName);
      const slotElement = shadowRoot.querySelector(selector);
      return slotElement?.assignedElements({
        flatten: true
      }) ?? [];
    },
    attachSlotListener(slotName, callback) {
      const shadowRoot = getShadowRoot();
      if (!shadowRoot) {
        requeue(slotName, callback, 0);
        return;
      }
      if (!doAttach(shadowRoot, slotName, callback)) {
        requeue(slotName, callback, 1);
      }
    },
    flushPendingListeners() {
      if (pendingListeners.length === 0) {
        return;
      }
      const shadowRoot = getShadowRoot();
      if (!shadowRoot) {
        return;
      }
      const listeners = pendingListeners.splice(0);
      for (const {slotName: slotName, callback: callback, attempts: attempts} of listeners) {
        if (!doAttach(shadowRoot, slotName, callback)) {
          requeue(slotName, callback, attempts + 1);
        }
      }
    },
    hasSlotContent(slotName = "") {
      return this.getSlottedElements(slotName).length > 0;
    }
  };
}

function runCallbacks(spanName, component, callbacks, ...args) {
  const end = debugSpan(spanName, component);
  try {
    callbacks.forEach(callback => callback(...args));
  } finally {
    end?.();
  }
}

function createLifecycleManager(component) {
  const onConnectedCallbacks = [];
  const onDisconnectedCallbacks = [];
  const onBeforeRenderCallbacks = [];
  const onAfterRenderCallbacks = [];
  const onUpdatedCallbacks = [];
  const onCleanupCallbacks = [];
  let connectedOnce = false;
  return {
    onConnected(callback) {
      onConnectedCallbacks.push(callback);
    },
    onDisconnected(callback) {
      onDisconnectedCallbacks.push(callback);
    },
    onBeforeRender(callback) {
      onBeforeRenderCallbacks.push(callback);
    },
    onAfterRender(callback) {
      onAfterRenderCallbacks.push(callback);
    },
    onUpdated(callback) {
      onUpdatedCallbacks.push(callback);
    },
    onCleanup(callback) {
      onCleanupCallbacks.push(callback);
    },
    executeConnected() {
      if (connectedOnce) {
        return;
      }
      connectedOnce = true;
      runCallbacks("lifecycle.connected", component, onConnectedCallbacks);
    },
    executeDisconnected() {
      runCallbacks("lifecycle.disconnected", component, onDisconnectedCallbacks);
    },
    executeBeforeRender() {
      runCallbacks("lifecycle.before-render", component, onBeforeRenderCallbacks);
    },
    executeAfterRender() {
      runCallbacks("lifecycle.after-render", component, onAfterRenderCallbacks);
    },
    executeUpdated(changedProperties) {
      runCallbacks("lifecycle.updated", component, onUpdatedCallbacks, changedProperties);
    },
    executeCleanups() {
      runCallbacks("lifecycle.cleanup", component, onCleanupCallbacks);
      onCleanupCallbacks.length = 0;
    },
    resetConnectedState() {
      connectedOnce = false;
    },
    hasConnectedOnce() {
      return connectedOnce;
    }
  };
}

function parseNumberAttribute(attributeValue, defaultValue) {
  const num = parseFloat(attributeValue);
  if (isNaN(num)) {
    return typeof defaultValue === "number" ? defaultValue : 0;
  }
  return num;
}

function parseJsonAttribute(attributeValue, typeHint, defaultValue) {
  try {
    return JSON.parse(attributeValue);
  } catch {
    if (defaultValue !== void 0) {
      return defaultValue;
    }
    return typeHint === "array" ? [] : null;
  }
}

function parseAnyAttribute(attributeValue) {
  try {
    return JSON.parse(attributeValue);
  } catch {
    return attributeValue;
  }
}

function emptyValueForType(typeHint) {
  switch (typeHint) {
   case "boolean":
    return false;

   case "number":
    return 0;

   case "string":
    return "";

   case "array":
    return [];

   case "object":
   case "json":
    return null;

   default:
    return null;
  }
}

function resolveAbsentAttributeValue(typeHint, defaultValue, isNullable) {
  if (typeHint === "boolean") {
    return false;
  }
  if (isNullable) {
    return null;
  }
  if (defaultValue !== void 0) {
    return defaultValue;
  }
  return emptyValueForType(typeHint);
}

function translateValue(typeHint, attributeValue, defaultValue, isNullable) {
  if (attributeValue === null) {
    return resolveAbsentAttributeValue(typeHint, defaultValue, isNullable);
  }
  switch (typeHint) {
   case "boolean":
    return attributeValue !== "false";

   case "number":
    return parseNumberAttribute(attributeValue, defaultValue);

   case "string":
    return attributeValue;

   case "array":
   case "object":
   case "json":
    return parseJsonAttribute(attributeValue, typeHint, defaultValue);

   case "any":
    return parseAnyAttribute(attributeValue);

   default:
    return attributeValue;
  }
}

function valueToAttributeString(propType, propertyValue) {
  if (propType === "boolean") {
    return propertyValue === true ? "true" : "false";
  }
  if (propType === "json" || propType === "object" || propType === "array") {
    return JSON.stringify(propertyValue);
  }
  return String(propertyValue);
}

function applyToState(propertyName, attributeValue, options, syncState) {
  const {propTypeRegistry: propTypeRegistry, getState: getState, getDefaults: getDefaults} = options;
  const propDef = propTypeRegistry.get(propertyName);
  const state = getState();
  if (!propDef || !state) {
    return;
  }
  syncState.applyingToState = true;
  try {
    const defaultValue = getDefaults()[propertyName];
    const typedValue = translateValue(propDef.type ?? "any", attributeValue, defaultValue, propDef.nullable ?? false);
    if (state[propertyName] !== typedValue) {
      state[propertyName] = typedValue;
    }
  } finally {
    syncState.applyingToState = false;
  }
}

function reflectToAttribute(propertyName, propertyValue, options, syncState) {
  if (syncState.applyingToState && !syncState.initialising) {
    return;
  }
  const {host: host, propTypeRegistry: propTypeRegistry} = options;
  const propDef = propTypeRegistry.get(propertyName);
  if (!shouldReflectProperty(propertyName, propDef)) {
    return;
  }
  syncState.reflectingToAttribute = true;
  try {
    const attributeName = propTypeRegistry.propertyToAttributeName(propertyName);
    const propType = propDef?.type ?? "any";
    const wasPresent = host.hasAttribute(attributeName);
    writeReflectedAttribute(host, attributeName, propType, propertyValue);
    recordSelfAddedAttribute(host, attributeName, wasPresent, syncState);
  } finally {
    syncState.reflectingToAttribute = false;
  }
}

function writeReflectedAttribute(host, attributeName, propType, propertyValue) {
  if (propertyValue === null || propertyValue === void 0) {
    if (host.hasAttribute(attributeName)) {
      host.removeAttribute(attributeName);
    }
    return;
  }
  if (propType === "boolean") {
    host.toggleAttribute(attributeName, propertyValue === true);
    return;
  }
  const stringValue = valueToAttributeString(propType, propertyValue);
  if (host.getAttribute(attributeName) !== stringValue) {
    host.setAttribute(attributeName, stringValue);
  }
}

function recordSelfAddedAttribute(host, attributeName, wasPresent, syncState) {
  if (!host.hasAttribute(attributeName)) {
    syncState.selfAddedAttributes.delete(attributeName);
    return;
  }
  if (!wasPresent) {
    syncState.selfAddedAttributes.add(attributeName);
  }
}

function createAttributeSyncService(options) {
  const syncState = {
    applyingToState: false,
    reflectingToAttribute: false,
    initialising: true,
    selfAddedAttributes: /* @__PURE__ */ new Set
  };
  return {
    applyAttributeToState(propertyName, attributeValue) {
      syncState.selfAddedAttributes.delete(options.propTypeRegistry.propertyToAttributeName(propertyName));
      applyToState(propertyName, attributeValue, options, syncState);
    },
    isSelfAddedAttribute(attributeName) {
      return syncState.selfAddedAttributes.has(attributeName);
    },
    reflectStateToAttribute(propertyName, propertyValue) {
      reflectToAttribute(propertyName, propertyValue, options, syncState);
    },
    handleAttributeChanged(attributeName, _oldValue, newValue) {
      if (syncState.reflectingToAttribute || !options.getState() || syncState.initialising) {
        return;
      }
      const propertyName = options.propTypeRegistry.attributeToPropertyName(attributeName);
      if (options.propTypeRegistry.get(propertyName)) {
        this.applyAttributeToState(propertyName, newValue);
      }
    },
    translateAttributeValue(typeHint, attributeValue, propertyName, isNullable = false) {
      return translateValue(typeHint, attributeValue, options.getDefaults()[propertyName], isNullable);
    },
    syncAllAttributesToState() {
      const propNames = options.propTypeRegistry.getPropertyNames();
      for (const attribute of Array.from(options.host.attributes)) {
        const propertyName = options.propTypeRegistry.attributeToPropertyName(attribute.name);
        if (propNames.includes(propertyName)) {
          this.applyAttributeToState(propertyName, attribute.value);
        }
      }
    },
    reflectAllStateToAttributes() {
      const state = options.getState();
      if (!state) {
        return;
      }
      for (const propName in state) {
        this.reflectStateToAttribute(propName, state[propName]);
      }
    },
    isApplyingToState: () => syncState.applyingToState,
    isReflectingToAttribute: () => syncState.reflectingToAttribute,
    isInitialising: () => syncState.initialising,
    setInitialising: value => {
      syncState.initialising = value;
    }
  };
}

function reflectChangedProps(ctx) {
  const {stateManager: stateManager, attributeSyncService: attributeSyncService} = ctx.options;
  const changedProps = stateManager.getChangedProps();
  if (changedProps.size === 0) {
    return;
  }
  const changedPropsCopy = stateManager.clearChangedProps();
  const state = stateManager.getState();
  if (state) {
    changedPropsCopy.forEach(propName => {
      if (Object.prototype.hasOwnProperty.call(state, propName)) {
        attributeSyncService.reflectStateToAttribute(propName, state[propName]);
      }
    });
  }
  ctx.options.lifecycleManager.executeUpdated(changedPropsCopy);
}

function executeRender(ctx) {
  const {getShadowRoot: getShadowRoot, isConnected: isConnected, renderVDOM: renderVDOM, refs: refs, lifecycleManager: lifecycleManager, onRenderComplete: onRenderComplete, componentName: componentName} = ctx.options;
  const shadowRoot = getShadowRoot();
  if (!shadowRoot || !isConnected()) {
    return ctx.oldVDOM;
  }
  lifecycleManager.executeBeforeRender();
  const vdomSpan = debugSpan("render.vdom", componentName);
  let newVirtualTree;
  try {
    newVirtualTree = renderVDOM();
  } finally {
    vdomSpan?.();
  }
  const patchSpan = debugSpan("render.patch", componentName);
  const domSpan = debugDOMSpan(componentName ?? "");
  try {
    patch(ctx.oldVDOM, newVirtualTree, refs, shadowRoot, null);
  } finally {
    domSpan?.();
    patchSpan?.();
  }
  reflectChangedProps(ctx);
  lifecycleManager.executeAfterRender();
  onRenderComplete?.();
  return newVirtualTree;
}

function createRenderScheduler(options) {
  let oldVDOM = null;
  let renderScheduled = false;
  let pendingAfterInit = false;
  const ctx = {
    get oldVDOM() {
      return oldVDOM;
    },
    options: options
  };
  return {
    scheduleRender() {
      debugMark(renderScheduled ? "render.coalesced" : "render.schedule", options.componentName);
      if (options.isInitialising()) {
        pendingAfterInit = true;
        return;
      }
      if (!options.isConnected()) {
        return;
      }
      if (!renderScheduled) {
        renderScheduled = true;
        const queuedSpan = debugSpan("render.queue");
        queueMicrotask(debugBind(() => {
          queuedSpan?.();
          renderScheduled = false;
          if (options.isConnected()) {
            oldVDOM = executeRender(ctx);
            options.lifecycleManager.executeConnected();
          }
        }));
      }
    },
    render() {
      oldVDOM = executeRender(ctx);
    },
    getOldVDOM() {
      return oldVDOM;
    },
    isScheduled() {
      return renderScheduled;
    },
    hasRendered() {
      return oldVDOM !== null;
    },
    setPendingAfterInit(value) {
      pendingAfterInit = value;
    },
    hasPendingAfterInit() {
      return pendingAfterInit;
    }
  };
}

const PAGE_STATE_ISLAND_ID = "piko-page-state";

const PAGE_STATE_VERSION = 1;

const MAX_PAGE_STATE_BYTES = 1024 * 1024;

const parsedIslands = /* @__PURE__ */ new WeakMap;

const warnedReasons = /* @__PURE__ */ new Set;

function warnOnce(reason) {
  if (warnedReasons.has(reason)) {
    return;
  }
  warnedReasons.add(reason);
  console.warn(`PageStateService: ${reason}`);
}

function isRecord(value) {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

const UNSAFE_KEYS = /* @__PURE__ */ new Set([ "__proto__", "constructor", "prototype" ]);

function parseIsland(element) {
  const text = element.textContent ?? "";
  if (text.length === 0) {
    return null;
  }
  if (text.length > MAX_PAGE_STATE_BYTES) {
    warnOnce(`the initial-state island is ${text.length} bytes, over the ${MAX_PAGE_STATE_BYTES} limit; ignored`);
    return null;
  }
  let raw;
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
  const island = {
    v: raw.v
  };
  if (isRecord(raw.page)) {
    island.page = raw.page;
  }
  if (isRecord(raw.components)) {
    const components = {};
    for (const [tag, slice] of Object.entries(raw.components)) {
      if (isRecord(slice)) {
        components[tag] = slice;
      }
    }
    island.components = components;
  }
  return island;
}

function readIsland(doc) {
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

function createPageStateService(options = {}) {
  const doc = options.document ?? (typeof document !== "undefined" ? document : void 0);
  return {
    read() {
      return readIsland(doc);
    },
    getPageState() {
      return readIsland(doc)?.page;
    },
    applyComponentState(tagName, state) {
      const slice = readIsland(doc)?.components?.[tagName.toLowerCase()];
      if (!slice) {
        return 0;
      }
      let applied = 0;
      for (const [key, value] of Object.entries(slice)) {
        if (UNSAFE_KEYS.has(key) || value === void 0) {
          continue;
        }
        if (!Object.prototype.hasOwnProperty.call(state, key)) {
          continue;
        }
        state[key] = value;
        applied++;
      }
      return applied;
    }
  };
}

const _PPElement = class _PPElement extends HTMLElement {
  constructor() {
    super();
    this._formDisabled = false;
    this.refs = {};
    this._initServices();
  }
  get oldVDOM() {
    return this._renderScheduler.getOldVDOM();
  }
  get renderScheduled() {
    return this._renderScheduler.isScheduled();
  }
  set renderScheduled(_value) {}
  get defaults() {
    return this._getDefaults();
  }
  get changedPropsSet() {
    return this._stateManager.getChangedProps();
  }
  _initServices() {
    const constructor = this.constructor;
    this._propTypeRegistry = createPropTypeRegistry({
      propTypes: constructor.propTypes
    });
    this._stateManager = createStateManager({
      tagName: this.tagName
    });
    this._pageStateService = createPageStateService();
    this._formAssociation = createFormAssociation({
      host: this,
      formAssociated: constructor.formAssociated
    });
    this._behaviourApplicator = createBehaviourApplicator({
      host: this,
      enabledBehaviours: constructor.enabledBehaviours,
      getBehaviour: getBehaviour
    });
    this._shadowDOMService = createShadowDOMService({
      host: this,
      componentCSS: constructor.css,
      delegatesFocus: constructor.formAssociated
    });
    this._slotManager = createSlotManager({
      getShadowRoot: () => this.shadowRoot,
      tagName: this.tagName
    });
    this._lifecycleManager = createLifecycleManager(this.localName);
    this._attributeSyncService = createAttributeSyncService({
      host: this,
      propTypeRegistry: this._propTypeRegistry,
      getState: () => this._stateManager.getState(),
      getDefaults: () => this._getDefaults()
    });
    this._renderScheduler = createRenderScheduler({
      componentName: this.localName,
      getShadowRoot: () => this.shadowRoot,
      isConnected: () => this.isConnected,
      isInitialising: () => this._attributeSyncService.isInitialising(),
      renderVDOM: () => this.renderVDOM(),
      refs: this.refs,
      lifecycleManager: this._lifecycleManager,
      stateManager: this._stateManager,
      attributeSyncService: this._attributeSyncService,
      onRenderComplete: () => this._slotManager.flushPendingListeners()
    });
    this._behaviourApplicator.applyBehaviours();
  }
  _getDefaults() {
    if (this._defaults) {
      return this._defaults;
    }
    this._defaults = {};
    const constructorDefaults = this.constructor.defaultProps;
    for (const propName of this._propTypeRegistry.getPropertyNames()) {
      const propTypeDefault = this._propTypeRegistry.getDefaultValue(propName);
      if (propTypeDefault !== void 0) {
        this._defaults[propName] = propTypeDefault;
        continue;
      }
      const constructorDefault = constructorDefaults?.[propName];
      if (constructorDefault !== void 0) {
        this._defaults[propName] = constructorDefault;
      }
    }
    return this._defaults;
  }
  static get observedAttributes() {
    const registry = createPropTypeRegistry({
      propTypes: this.propTypes
    });
    return registry.deriveObservedAttributes();
  }
  static get css() {
    return void 0;
  }
  get $$ctx() {
    return this._stateManager.getContext();
  }
  get internals() {
    return this._formAssociation.getInternals();
  }
  get formDisabled() {
    return this._formDisabled;
  }
  get effectiveDisabled() {
    return Boolean(this.state?.disabled) || this._formDisabled;
  }
  [/* @__PURE__ */ Symbol.for("piko.debug.state")]() {
    return snapshotState(toRaw(this._stateManager.getState()));
  }
  get state() {
    return this._stateManager.getState();
  }
  setState(partialState) {
    this._stateManager.setState(partialState);
  }
  onConnected(callback) {
    this._lifecycleManager.onConnected(callback);
  }
  onDisconnected(callback) {
    this._lifecycleManager.onDisconnected(callback);
  }
  onBeforeRender(callback) {
    this._lifecycleManager.onBeforeRender(callback);
  }
  onAfterRender(callback) {
    this._lifecycleManager.onAfterRender(callback);
  }
  onUpdated(callback) {
    this._lifecycleManager.onUpdated(callback);
  }
  onCleanup(callback) {
    this._lifecycleManager.onCleanup(callback);
  }
  getSlottedElements(slotName = "") {
    return this._slotManager.getSlottedElements(slotName);
  }
  attachSlotListener(slotName, callback) {
    this._slotManager.attachSlotListener(slotName, callback);
  }
  hasSlotContent(slotName = "") {
    return this._slotManager.hasSlotContent(slotName);
  }
  renderVDOM() {
    console.warn(`PPElement: renderVDOM() called on base class for ${this.tagName}.`);
    return dom.cmt(`No VDOM for ${this.tagName}`, `${this.tagName}-default-vdom`);
  }
  render() {
    this._renderScheduler.render();
  }
  scheduleRender() {
    this._renderScheduler.scheduleRender();
  }
  init(optsFromInstance) {
    this._attributeSyncService.setInitialising(true);
    this._renderScheduler.setPendingAfterInit(false);
    this._stateManager.setContext(optsFromInstance);
    this._shadowDOMService.ensureShadowRoot();
    const state = this._stateManager.getState();
    if (state) {
      const defaults = this._getDefaults();
      for (const propName of this._propTypeRegistry.getPropertyNames()) {
        if (!(propName in state) && defaults[propName] !== void 0) {
          state[propName] = defaults[propName];
        }
      }
      this._pageStateService.applyComponentState(this.tagName.toLowerCase(), state);
    }
    this._attributeSyncService.syncAllAttributesToState();
    if (this._formAssociation.isFormAssociated()) {
      this._defaultFormValue = state?.value;
    }
    this._attributeSyncService.reflectAllStateToAttributes();
    this._attributeSyncService.setInitialising(false);
    this._stateManager.clearChangedProps();
    if (this._renderScheduler.hasPendingAfterInit()) {
      this.scheduleRender();
    } else if (this.isConnected && !this._renderScheduler.hasRendered()) {
      this.render();
      this._lifecycleManager.executeConnected();
    }
  }
  connectedCallback() {
    if (!this._stateManager.hasState()) {
      console.warn(`PPElement ${this.tagName}: connectedCallback - init() incomplete or $$ctx not set.`);
    }
    if (this._stateManager.hasState() && !this._attributeSyncService.isInitialising() && this.isConnected) {
      if (!this._renderScheduler.hasRendered()) {
        this.scheduleRender();
      } else {
        this._lifecycleManager.executeConnected();
      }
    }
  }
  formResetCallback() {
    const state = this.state;
    if (!state || !this._formAssociation.isFormAssociated()) {
      return;
    }
    state.value = this._defaultFormValue ?? "";
    if (this._updateFormState) {
      queueMicrotask(this._updateFormState);
    }
  }
  formDisabledCallback(disabled) {
    if (!this.state || !this._formAssociation.isFormAssociated() || this._formDisabled === disabled) {
      return;
    }
    this._formDisabled = disabled;
    const internals = this._formAssociation.getInternals();
    if (internals && "ariaDisabled" in internals) {
      internals.ariaDisabled = this.effectiveDisabled ? "true" : null;
    }
    this.scheduleRender();
  }
  formStateRestoreCallback(restored, _mode) {
    const state = this.state;
    if (!state || !this._formAssociation.isFormAssociated()) {
      return;
    }
    state.value = restored;
    if (this._updateFormState) {
      queueMicrotask(this._updateFormState);
    }
  }
  disconnectedCallback() {
    this._lifecycleManager.executeDisconnected();
    this._lifecycleManager.executeCleanups();
    this._lifecycleManager.resetConnectedState();
  }
  hasSelfAddedAttribute(attributeName) {
    return this._attributeSyncService.isSelfAddedAttribute(attributeName);
  }
  attributeChangedCallback(attributeName, _oldValue, newValue) {
    if (this._attributeSyncService.isReflectingToAttribute() || !this._stateManager.getState() || this._attributeSyncService.isInitialising()) {
      return;
    }
    const propertyName = this._propTypeRegistry.attributeToPropertyName(attributeName);
    const propDef = this._propTypeRegistry.get(propertyName);
    if (propDef) {
      this.applyHtmlAttributeToState(propertyName, newValue);
      if (propertyName === "value" && this._formAssociation.isFormAssociated()) {
        this._defaultFormValue = this.state?.value;
      }
    }
  }
  applyHtmlAttributeToState(propertyName, attributeValue) {
    this._attributeSyncService.applyAttributeToState(propertyName, attributeValue);
  }
  reflectStatePropertyToAttribute(propertyName, propertyValue) {
    this._attributeSyncService.reflectStateToAttribute(propertyName, propertyValue);
  }
  translateAttributeValue(typeHint, attributeValue, propertyName, isNullable = false) {
    return this._attributeSyncService.translateAttributeValue(typeHint, attributeValue, propertyName, isNullable);
  }
  attributeNameToPropertyName(attributeName) {
    return this._propTypeRegistry.attributeToPropertyName(attributeName);
  }
  static propertyNameToAttributeName(propertyName) {
    return propertyToAttributeName(propertyName);
  }
};

_PPElement.enabledBehaviours = [];

_PPElement.formAssociated = false;

let PPElement = _PPElement;

const svgCache = /* @__PURE__ */ new Map;

const fetchPromises = /* @__PURE__ */ new Map;

class PikoSvgInline extends HTMLElement {
  constructor() {
    super(...arguments);
    this._src = "";
    this._abortController = null;
  }
  static get observedAttributes() {
    return [ "src" ];
  }
  get src() {
    return this._src;
  }
  set src(value) {
    if (this._src !== value) {
      this._src = value;
      this.setAttribute("src", value);
      void this._loadSvg();
    }
  }
  connectedCallback() {
    const srcAttr = this.getAttribute("src");
    if (srcAttr && srcAttr !== this._src) {
      this._src = srcAttr;
      void this._loadSvg();
    }
  }
  disconnectedCallback() {
    this._abortController?.abort();
    this._abortController = null;
  }
  attributeChangedCallback(name, oldValue, newValue) {
    if (name === "src" && newValue !== oldValue && newValue !== this._src) {
      this._src = newValue ?? "";
      void this._loadSvg();
    }
  }
  async _loadSvg() {
    const src = this._src;
    if (!src) {
      return;
    }
    this._abortController?.abort();
    this._abortController = new AbortController;
    const signal = this._abortController.signal;
    try {
      const svgContent = await this._fetchSvg(src, signal);
      if (signal.aborted) {
        return;
      }
      this._inlineSvg(svgContent);
    } catch (err) {
      if (signal.aborted) {
        return;
      }
      console.warn(`PikoSvgInline: Failed to load SVG from ${src}`, err);
      this.innerHTML = `\x3c!-- piko-svg-inline error: failed to load ${src} --\x3e`;
    }
  }
  async _fetchSvg(src, signal) {
    const cached = svgCache.get(src);
    if (cached) {
      return cached;
    }
    const existingPromise = fetchPromises.get(src);
    if (existingPromise) {
      return existingPromise;
    }
    const fetchPromise = this._doFetch(src, signal);
    fetchPromises.set(src, fetchPromise);
    try {
      const result = await fetchPromise;
      svgCache.set(src, result);
      return result;
    } finally {
      fetchPromises.delete(src);
    }
  }
  async _doFetch(src, signal) {
    const response = await fetch(src, {
      signal: signal
    });
    if (!response.ok) {
      throw new Error(`HTTP ${response.status}: ${response.statusText}`);
    }
    const text = await response.text();
    if (!text.includes("<svg")) {
      throw new Error("Response is not valid SVG");
    }
    return text;
  }
  _inlineSvg(svgContent) {
    const parser = new DOMParser;
    const doc = parser.parseFromString(svgContent, "image/svg+xml");
    const svgElement = doc.querySelector("svg");
    if (!svgElement) {
      console.warn("PikoSvgInline: No SVG element found in response");
      return;
    }
    for (const attr of Array.from(this.attributes)) {
      if (attr.name === "src") {
        continue;
      }
      if (attr.name === "class") {
        const existingClass = svgElement.getAttribute("class") ?? "";
        const mergedClass = existingClass ? `${existingClass} ${attr.value}` : attr.value;
        svgElement.setAttribute("class", mergedClass);
      } else if (!svgElement.hasAttribute(attr.name)) {
        svgElement.setAttribute(attr.name, attr.value);
      }
    }
    replaceElementWithTracking(this, svgElement, {
      watchProps: [ "src" ]
    });
  }
}

function registerPikoSvgInline() {
  if (!customElements.get("piko-svg-inline")) {
    customElements.define("piko-svg-inline", PikoSvgInline);
  }
}

capturePageCSPToken(document);

registerPikoSvgInline();

export { PPElement, dom, makeReactive, registerBehaviour, registerPikoSvgInline };
//# sourceMappingURL=ppframework.components.es.js.map
