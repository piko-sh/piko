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

const SSE_URL = "/_piko/dev/events";

const MAX_RECONNECTS = 30;

const BASE_DELAY_MS = 500;

const MAX_DELAY_STEPS = 5;

const PREVIEW_PREFIX = "/_piko/dev/preview/";

const RENDER_SUFFIX = "/render";

const PREVIEW_SOURCE_DIRECTORIES = {
  email: "emails/",
  pdf: "pdfs/",
  page: "pages/",
  partial: "partials/"
};

function isRouteAffected(currentPath, affectedRoutes) {
  if (affectedRoutes.length === 0 || affectedRoutes.includes("*")) {
    return true;
  }
  return affectedRoutes.some(route => currentPath === route || currentPath.startsWith(`${route}/`));
}

function previewSourcePath(currentPath) {
  if (!currentPath.startsWith(PREVIEW_PREFIX)) {
    return null;
  }
  const rest = currentPath.slice(PREVIEW_PREFIX.length);
  const slashIndex = rest.indexOf("/");
  if (slashIndex === -1) {
    return null;
  }
  const directory = PREVIEW_SOURCE_DIRECTORIES[rest.slice(0, slashIndex)];
  if (directory === void 0) {
    return null;
  }
  let templatePath = rest.slice(slashIndex + 1);
  if (templatePath.endsWith(RENDER_SUFFIX)) {
    templatePath = templatePath.slice(0, -RENDER_SUFFIX.length);
  }
  return `${directory}${templatePath}.pk`;
}

function reloadChangedPreview(affectedPaths) {
  const sourcePath = previewSourcePath(window.location.pathname);
  if (sourcePath === null || !(affectedPaths.includes(sourcePath) || affectedPaths.includes("*"))) {
    return;
  }
  console.debug("[piko/dev] Preview template changed, reloading");
  const embed = document.querySelector('embed[type="application/pdf"]');
  if (embed) {
    const url = new URL(embed.src);
    url.searchParams.set("_t", String(Date.now()));
    embed.src = url.toString();
    return;
  }
  window.location.reload();
}

function parseEventData(event) {
  try {
    return JSON.parse(String(event.data));
  } catch (error) {
    console.warn("[piko/dev] Ignoring a dev event with invalid JSON.", error);
    return null;
  }
}

function installDevReload(pk, createEventSource = url => new EventSource(url)) {
  let eventSource = null;
  let reconnectCount = 0;
  let reconnectTimer = null;
  let hasDirtyForm = false;
  const removeHooks = [ pk.hooks.on("form:dirty", () => {
    hasDirtyForm = true;
  }), pk.hooks.on("form:clean", () => {
    hasDirtyForm = false;
  }) ];
  const refreshAfterRebuild = affectedRoutes => {
    if (!isRouteAffected(window.location.pathname, affectedRoutes)) {
      console.debug("[piko/dev] Rebuild did not affect current page");
      return;
    }
    if (hasDirtyForm) {
      console.debug("[piko/dev] Skipping refresh: dirty form");
      return;
    }
    console.debug("[piko/dev] Soft-refreshing page");
    pk.nav.navigate(window.location.href, {
      replace: true,
      scroll: false
    }).catch(error => {
      console.error("[piko/dev] Soft refresh failed.", error);
    });
  };
  const connect = () => {
    reconnectTimer = null;
    const source = createEventSource(SSE_URL);
    eventSource = source;
    source.onopen = () => {
      reconnectCount = 0;
      console.debug("[piko/dev] Connected to dev event stream");
    };
    source.addEventListener("rebuild-complete", event => {
      const data = parseEventData(event);
      if (data) {
        refreshAfterRebuild(data.affectedRoutes);
      }
    });
    source.addEventListener("template-changed", event => {
      const data = parseEventData(event);
      if (data) {
        reloadChangedPreview(data.affectedPaths);
      }
    });
    source.onerror = () => {
      source.close();
      eventSource = null;
      if (reconnectCount < MAX_RECONNECTS) {
        reconnectCount++;
        reconnectTimer = setTimeout(connect, BASE_DELAY_MS * Math.min(reconnectCount, MAX_DELAY_STEPS));
      }
    };
  };
  connect();
  return {
    destroy() {
      if (reconnectTimer !== null) {
        clearTimeout(reconnectTimer);
        reconnectTimer = null;
      }
      eventSource?.close();
      eventSource = null;
      for (const removeHook of removeHooks.splice(0)) {
        removeHook();
      }
    }
  };
}

waitForPiko("dev").then(pk => {
  const reload = installDevReload(pk);
  window.addEventListener("beforeunload", () => reload.destroy(), {
    once: true
  });
  console.debug("[piko/dev] Extension loaded - auto-refresh enabled");
}).catch(error => console.error("[piko/dev]", error instanceof Error ? error.message : error));
//# sourceMappingURL=ppframework.dev.es.js.map
