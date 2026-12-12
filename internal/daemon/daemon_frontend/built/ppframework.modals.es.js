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

const BACKDROP_ATTRIBUTE = "modal-backdrop";

function resolveModal(doc, modalId) {
  if (!modalId) {
    return null;
  }
  const byId = doc.getElementById(modalId);
  if (byId) {
    return byId;
  }
  try {
    return doc.querySelector(modalId);
  } catch {
    return null;
  }
}

function isOpen(modal) {
  return modal.isConnected && (modal.hasAttribute("open") || modal.open === true);
}

function pruneDisconnected(tracked) {
  for (const modal of tracked) {
    if (!modal.isConnected) {
      tracked.delete(modal);
    }
  }
}

function topmostOpenModal(doc, tracked) {
  pruneDisconnected(tracked);
  const trackedOpen = Array.from(tracked).filter(isOpen);
  if (trackedOpen.length > 0) {
    return trackedOpen[trackedOpen.length - 1];
  }
  const marked = Array.from(doc.querySelectorAll("[modal]")).filter(isOpen);
  return marked.length > 0 ? marked[marked.length - 1] : null;
}

function closeModal(modal) {
  if (typeof modal.close === "function") {
    modal.close();
  } else {
    modal.removeAttribute("open");
  }
}

function backdropModalFor(event, doc) {
  const path = event.composedPath();
  const target = path[0];
  if (!(target instanceof Element)) {
    return null;
  }
  const isBackdrop = target.hasAttribute("modal") || target.hasAttribute(BACKDROP_ATTRIBUTE);
  if (!isBackdrop) {
    return null;
  }
  const view = doc.defaultView;
  for (const node of path) {
    if (view && node instanceof view.HTMLElement && node.hasAttribute("modal")) {
      const modal = node;
      return isOpen(modal) ? modal : null;
    }
  }
  return null;
}

function installModalBehaviour(config, hooks, doc = document) {
  const closeOnEscape = config?.disableCloseOnEscape !== true;
  const closeOnBackdrop = config?.disableCloseOnBackdrop !== true;
  const tracked = /* @__PURE__ */ new Set;
  const view = doc.defaultView;
  const cleanups = [];
  if (hooks) {
    cleanups.push(hooks.on("modal:open", payload => {
      pruneDisconnected(tracked);
      const modal = resolveModal(doc, payload.modalId);
      if (modal) {
        tracked.delete(modal);
        tracked.add(modal);
      }
    }));
    cleanups.push(hooks.on("modal:close", payload => {
      const modal = resolveModal(doc, payload.modalId);
      if (modal) {
        tracked.delete(modal);
      }
    }));
  }
  const listen = (target, type, handler, capture) => {
    if (!target) {
      return;
    }
    target.addEventListener(type, handler, capture);
    cleanups.push(() => target.removeEventListener(type, handler, capture));
  };
  if (closeOnEscape) {
    listen(view, "keydown", event => {
      const keyEvent = event;
      if (keyEvent.key !== "Escape" || keyEvent.defaultPrevented) {
        return;
      }
      const modal = topmostOpenModal(doc, tracked);
      if (modal) {
        closeModal(modal);
      }
    }, false);
  } else {
    listen(view, "keydown", event => {
      if (event.key === "Escape" && topmostOpenModal(doc, tracked)) {
        event.stopPropagation();
      }
    }, true);
  }
  if (closeOnBackdrop) {
    listen(view, "click", event => {
      if (event.defaultPrevented) {
        return;
      }
      const modal = backdropModalFor(event, doc);
      if (modal) {
        closeModal(modal);
      }
    }, false);
  } else {
    listen(view, "click", event => {
      if (backdropModalFor(event, doc)) {
        event.stopPropagation();
      }
    }, true);
  }
  return {
    destroy() {
      for (const cleanup of cleanups.splice(0)) {
        cleanup();
      }
      tracked.clear();
    }
  };
}

function findHelperModal(helperName, triggerElement, modalName) {
  if (typeof modalName === "string" && modalName) {
    const selector = `[modal="${modalName}"]`;
    const named = document.querySelector(selector);
    if (!named) {
      console.warn(`${helperName}: Could not find any modal with selector: ${selector}`);
    }
    return named;
  }
  const enclosing = triggerElement.closest("[modal]");
  if (!enclosing) {
    console.warn(`${helperName}: The triggering element is not inside a [modal].`, {
      triggerElement: triggerElement
    });
  }
  return enclosing;
}

function registerShowModal(pk) {
  pk.registerHelper("showModal", (element, _event) => {
    const selector = element.dataset.modalSelector;
    if (!selector) {
      console.warn('helpers.showModal() requires a "data-modal-selector" attribute.', element);
      return;
    }
    void pk.modal.open({
      selector: selector,
      params: /* @__PURE__ */ new Map,
      title: element.dataset.modalTitle ?? "",
      message: element.dataset.modalMessage ?? "",
      cancelLabel: element.dataset.modalCancelMessage ?? "",
      triggerElement: element
    });
  });
}

function registerModalMethodHelpers(pk) {
  pk.registerHelper("closeModal", (triggerElement, _event, ...args) => {
    const modal = findHelperModal("closeModal", triggerElement, args[0]);
    if (!modal) {
      return;
    }
    if (typeof modal.close === "function") {
      modal.close();
    } else {
      console.error(`The found modal does not have a public 'close()' method.`, {
        modalToClose: modal
      });
    }
  });
  pk.registerHelper("updateModal", (triggerElement, _event, ...args) => {
    const modal = findHelperModal("updateModal", triggerElement, args[0]);
    if (!modal) {
      return;
    }
    if (typeof modal.update === "function") {
      modal.update();
    } else {
      console.error(`The found modal does not have a public 'update()' method.`, {
        modalToUpdate: modal
      });
    }
  });
}

function registerReloadPartial(pk) {
  pk.registerHelper("reloadPartial", (_triggerElement, _event, ...args) => {
    const selector = args[0];
    if (!selector || typeof selector !== "string") {
      console.error("reloadPartial helper requires a CSS selector string as its first argument.");
      return;
    }
    const partialToReload = document.querySelector(selector);
    if (!partialToReload) {
      console.warn(`reloadPartial: Could not find an element with the selector "${selector}".`);
      return;
    }
    if (typeof partialToReload.reload === "function") {
      partialToReload.reload();
    } else if (partialToReload.hasAttribute("partial") && partialToReload.hasAttribute("src")) {
      partialToReload.dispatchEvent(new CustomEvent("pk-reload-partial", {
        bubbles: true
      }));
    } else {
      console.error(`The element matching "${selector}" does not have a public 'reload()' method.`);
    }
  });
}

function initModals(pk) {
  installModalBehaviour(pk.getModuleConfig("modals"), pk.hooks);
  registerShowModal(pk);
  registerModalMethodHelpers(pk);
  registerReloadPartial(pk);
  console.debug("[piko/modals] Extension loaded - helpers: showModal, closeModal, updateModal, reloadPartial");
}

waitForPiko("modals").then(initModals).catch(error => console.error(error instanceof Error ? error.message : error));
//# sourceMappingURL=ppframework.modals.es.js.map
