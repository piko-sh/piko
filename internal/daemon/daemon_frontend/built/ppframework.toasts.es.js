const MAX_WAIT_MS = 5e3;

const POLL_INTERVAL_MS = 10;

function waitForPiko(extensionName) {
  return new Promise((resolve, reject) => {
    const startTime = Date.now();
    const check = () => {
      if (typeof window !== "undefined" && window.piko) {
        window.piko.ready(() => resolve(window.piko));
        return;
      }
      if (Date.now() - startTime > MAX_WAIT_MS) {
        reject(new Error(`[piko/${extensionName}] Timed out waiting for piko core.`));
        return;
      }
      setTimeout(check, POLL_INTERVAL_MS);
    };
    check();
  });
}

const SHOW_TOAST_EVENT = "pk-show-toast";

const DEFAULT_DURATION_MS = 5e3;

const DEFAULT_MAX_VISIBLE = 5;

const DEFAULT_POSITION = "bottom-right";

const MAX_DURATION_MS = 2147483647;

const LEAVE_TRANSITION_MS = 200;

const STYLE_ELEMENT_ID = "piko-toast-styles";

const KNOWN_VARIANTS = /* @__PURE__ */ new Set([ "success", "error", "warning", "info" ]);

const POSITION_ALIASES = {
  "top-right": "top-right",
  "top-left": "top-left",
  "bottom-right": "bottom-right",
  "bottom-left": "bottom-left",
  "top-centre": "top-centre",
  "top-center": "top-centre",
  "bottom-centre": "bottom-centre",
  "bottom-center": "bottom-centre"
};

const TOAST_STYLES = `\n:where(.piko-toast-container) {\n    position: fixed;\n    z-index: var(--piko-toast-z-index, 10000);\n    display: flex;\n    flex-direction: column;\n    gap: var(--piko-toast-gap, 8px);\n    width: var(--piko-toast-width, 360px);\n    max-width: calc(100vw - 2 * var(--piko-toast-offset, 16px));\n    pointer-events: none;\n}\n:where(.piko-toast-container[data-position^="top"]) { top: var(--piko-toast-offset, 16px); }\n:where(.piko-toast-container[data-position^="bottom"]) { bottom: var(--piko-toast-offset, 16px); flex-direction: column-reverse; }\n:where(.piko-toast-container[data-position$="right"]) { right: var(--piko-toast-offset, 16px); }\n:where(.piko-toast-container[data-position$="left"]) { left: var(--piko-toast-offset, 16px); }\n:where(.piko-toast-container[data-position$="centre"]) { left: 50%; transform: translateX(-50%); }\n:where(.piko-toast) {\n    display: flex;\n    align-items: flex-start;\n    gap: 12px;\n    box-sizing: border-box;\n    padding: var(--piko-toast-padding, 12px 16px);\n    border-left: 4px solid var(--piko-toast-accent, var(--piko-toast-info, #2563eb));\n    border-radius: var(--piko-toast-border-radius, 8px);\n    background: var(--piko-toast-background, #1f2937);\n    color: var(--piko-toast-color, #f9fafb);\n    box-shadow: var(--piko-toast-shadow, 0 10px 25px rgba(0, 0, 0, 0.2));\n    font: var(--piko-toast-font, inherit);\n    pointer-events: auto;\n    opacity: 1;\n    transform: none;\n    transition: opacity ${LEAVE_TRANSITION_MS}ms ease, transform ${LEAVE_TRANSITION_MS}ms ease;\n}\n@starting-style { :where(.piko-toast) { opacity: 0; transform: translateY(8px); } }\n:where(.piko-toast[data-variant="success"]) { --piko-toast-accent: var(--piko-toast-success, #16a34a); }\n:where(.piko-toast[data-variant="error"]) { --piko-toast-accent: var(--piko-toast-error, #dc2626); }\n:where(.piko-toast[data-variant="warning"]) { --piko-toast-accent: var(--piko-toast-warning, #d97706); }\n:where(.piko-toast[data-variant="info"]) { --piko-toast-accent: var(--piko-toast-info, #2563eb); }\n:where(.piko-toast.piko-toast--leaving) { opacity: 0; transform: translateY(8px); }\n:where(.piko-toast__message) { flex: 1; margin: 0; overflow-wrap: anywhere; }\n:where(.piko-toast__close) {\n    flex: none;\n    margin: 0;\n    padding: 0 4px;\n    border: 0;\n    background: none;\n    color: inherit;\n    font: inherit;\n    font-size: 1.25em;\n    line-height: 1;\n    cursor: pointer;\n    opacity: 0.7;\n}\n:where(.piko-toast__close:hover, .piko-toast__close:focus-visible) { opacity: 1; }\n@media (prefers-reduced-motion: reduce) { :where(.piko-toast) { transition: none; } }\n`;

function resolveToastsConfig(config) {
  const rawPosition = typeof config?.position === "string" ? config.position.trim().toLowerCase() : "";
  const position = POSITION_ALIASES[rawPosition] ?? DEFAULT_POSITION;
  if (rawPosition !== "" && !(rawPosition in POSITION_ALIASES)) {
    console.warn(`[piko/toasts] Unknown position "${config?.position}", using "${DEFAULT_POSITION}".`);
  }
  return {
    position: position,
    defaultDuration: positiveIntegerOr(config?.defaultDuration, DEFAULT_DURATION_MS, MAX_DURATION_MS),
    maxVisible: positiveIntegerOr(config?.maxVisible, DEFAULT_MAX_VISIBLE)
  };
}

function positiveIntegerOr(value, fallback, maximum = Number.MAX_SAFE_INTEGER) {
  if (typeof value === "number" && Number.isFinite(value) && value > 0) {
    return Math.min(Math.floor(value), maximum);
  }
  return fallback;
}

function resolveDuration(duration, defaultDuration) {
  let parsed = Number.NaN;
  if (typeof duration === "number") {
    parsed = duration;
  } else if (typeof duration === "string" && duration.trim() !== "") {
    parsed = Number(duration);
  }
  if (!Number.isFinite(parsed) || parsed < 0) {
    return defaultDuration;
  }
  return Math.min(Math.floor(parsed), MAX_DURATION_MS);
}

function ensureToastStyles(doc) {
  const marked = doc;
  if (marked.__pikoToastStyles || doc.getElementById(STYLE_ELEMENT_ID)) {
    return;
  }
  const view = doc.defaultView;
  const SheetConstructor = view?.CSSStyleSheet;
  if (SheetConstructor && "adoptedStyleSheets" in doc && typeof SheetConstructor.prototype.replaceSync === "function") {
    try {
      const sheet = new SheetConstructor;
      sheet.replaceSync(TOAST_STYLES);
      doc.adoptedStyleSheets = [ ...doc.adoptedStyleSheets, sheet ];
      marked.__pikoToastStyles = true;
      return;
    } catch (error) {
      console.warn("[piko/toasts] Constructable stylesheet failed, using a style element.", error);
    }
  }
  const style = doc.createElement("style");
  style.id = STYLE_ELEMENT_ID;
  const token = readPageToken(doc);
  if (token !== "") {
    style.nonce = token;
  }
  style.textContent = TOAST_STYLES;
  doc.head.appendChild(style);
  marked.__pikoToastStyles = true;
}

function readPageToken(doc) {
  const script = doc.querySelector("script[nonce]");
  if (!script) {
    return "";
  }
  if (script.nonce) {
    return script.nonce;
  }
  return script.getAttribute("nonce") ?? "";
}

function createToastElement(doc, message, variant, onDismiss) {
  const toast = doc.createElement("div");
  toast.className = "piko-toast";
  toast.dataset.variant = KNOWN_VARIANTS.has(variant) ? variant : "info";
  const urgent = variant === "error" || variant === "warning";
  toast.setAttribute("role", urgent ? "alert" : "status");
  toast.setAttribute("aria-live", urgent ? "assertive" : "polite");
  const text = doc.createElement("p");
  text.className = "piko-toast__message";
  text.textContent = message;
  toast.appendChild(text);
  const close = doc.createElement("button");
  close.type = "button";
  close.className = "piko-toast__close";
  close.setAttribute("aria-label", "Dismiss notification");
  close.textContent = "×";
  close.addEventListener("click", onDismiss);
  toast.appendChild(close);
  return toast;
}

function installToasts(config, doc = document) {
  const resolved = resolveToastsConfig(config);
  const timers = /* @__PURE__ */ new Map;
  let container = null;
  const getContainer = () => {
    if (container?.isConnected) {
      return container;
    }
    container = doc.createElement("div");
    container.className = "piko-toast-container";
    container.dataset.position = resolved.position;
    container.setAttribute("role", "region");
    container.setAttribute("aria-label", "Notifications");
    doc.body.appendChild(container);
    return container;
  };
  const remove = toast => {
    const timer = timers.get(toast);
    if (timer !== void 0) {
      clearTimeout(timer);
    }
    timers.delete(toast);
    toast.remove();
  };
  const dismiss = toast => {
    if (toast.classList.contains("piko-toast--leaving")) {
      return;
    }
    const timer = timers.get(toast);
    if (timer !== void 0) {
      clearTimeout(timer);
    }
    toast.classList.add("piko-toast--leaving");
    timers.set(toast, setTimeout(() => remove(toast), LEAVE_TRANSITION_MS));
  };
  const show = detail => {
    const message = detail.message === void 0 || detail.message === null ? "" : String(detail.message);
    if (message === "") {
      console.warn("[piko/toasts] Toast requested without a message.");
      return null;
    }
    const variant = typeof detail.variant === "string" && detail.variant !== "" ? detail.variant : "info";
    const duration = resolveDuration(detail.duration, resolved.defaultDuration);
    ensureToastStyles(doc);
    const host = getContainer();
    const toast = createToastElement(doc, message, variant, () => dismiss(toast));
    host.appendChild(toast);
    const active = Array.from(host.querySelectorAll(".piko-toast:not(.piko-toast--leaving)"));
    for (const oldest of active.slice(0, Math.max(0, active.length - resolved.maxVisible))) {
      dismiss(oldest);
    }
    if (duration > 0) {
      timers.set(toast, setTimeout(() => dismiss(toast), duration));
    }
    return toast;
  };
  const onShowToast = event => {
    const detail = event.detail ?? {};
    queueMicrotask(() => {
      if (event.defaultPrevented) {
        return;
      }
      show(detail);
    });
  };
  doc.addEventListener(SHOW_TOAST_EVENT, onShowToast);
  return {
    show: show,
    destroy() {
      doc.removeEventListener(SHOW_TOAST_EVENT, onShowToast);
      for (const toast of Array.from(timers.keys())) {
        remove(toast);
      }
      container?.remove();
      container = null;
    }
  };
}

function buildToastDetail(args) {
  const message = args[0];
  if (message === void 0 || message === null || message === "") {
    return null;
  }
  const detail = {
    message: String(message),
    variant: args[1] === void 0 || args[1] === null || args[1] === "" ? "info" : String(args[1])
  };
  if (args[2] !== void 0 && args[2] !== null && args[2] !== "") {
    const duration = Number(args[2]);
    if (Number.isFinite(duration)) {
      detail.duration = duration;
    }
  }
  return detail;
}

function registerHelpers(pk) {
  pk.registerHelper("showToast", (_triggerElement, _event, ...args) => {
    const detail = buildToastDetail(args);
    if (!detail) {
      console.warn("showToast helper called without a message.");
      return;
    }
    document.dispatchEvent(new CustomEvent(SHOW_TOAST_EVENT, {
      detail: detail,
      cancelable: true
    }));
  });
}

function initToasts(pk) {
  installToasts(pk.getModuleConfig("toasts"));
  registerHelpers(pk);
  console.debug("[piko/toasts] Extension loaded - helpers: showToast");
}

waitForPiko("toasts").then(initToasts).catch(error => console.error(error instanceof Error ? error.message : error));
//# sourceMappingURL=ppframework.toasts.es.js.map
