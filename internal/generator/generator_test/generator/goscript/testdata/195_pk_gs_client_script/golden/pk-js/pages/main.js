import { _createPagePKContext, _currentPageVisit } from "/_piko/dist/ppframework.core.es.js";
const __instances__ = /* @__PURE__ */ new WeakMap();
export const __PARTIAL_ID__ = "pages_main_594861c5";
async function __getInstance__() {
  return __instances__.get(_currentPageVisit());
}
async function __createInstance__(__scope__, __visit__) {
  const pk = _createPagePKContext(__scope__, __visit__);
  const $gsModule = import("/_piko/gs/<generation>/products/main/packages/piko.sh/app/pages/main/index.mjs");
  const $gsPage = {
    span: (name, detail) => {
      const tracer = globalThis[/* @__PURE__ */ Symbol.for("piko.debug.trace.runtime/1")]?.active;
      if (!tracer) {
        return void 0;
      }
      const start = performance.now();
      const context = tracer.captureContext() ?? null;
      return () => tracer.recordSpan(name, performance.now() - start, detail, context);
    },
    event: (e) => {
      const target = e?.target ?? {};
      const detail = e?.detail;
      let text = "";
      if (detail !== void 0 && detail !== null) {
        try {
          text = typeof detail === "string" ? detail : JSON.stringify(detail);
        } catch {
          text = String(detail);
        }
      }
      return {
        type: String(e?.type ?? ""),
        value: typeof target.value === "string" ? target.value : "",
        checked: target.checked === true,
        key: typeof e?.key === "string" ? e.key : "",
        detail: text
      };
    }
  };
  async function handleClick(e) {
    const product = await $gsModule;
    const end = $gsPage.span("gs.handleClick", "main.pk");
    try {
      product.handleClick();
    } finally {
      end?.();
    }
  }
  async function rename(e) {
    const product = await $gsModule;
    const end = $gsPage.span("gs.rename", "main.pk");
    try {
      product.rename($gsPage.event(e));
    } finally {
      end?.();
    }
  }
  return { handleClick, rename };
}
export async function handleClick(event, ...args) {
  return (await __getInstance__())?.handleClick(...args);
}
export async function rename(event, ...args) {
  return (await __getInstance__())?.rename(...args);
}
export function __reinit__(__visit__ = _currentPageVisit()) {
  const __s__ = document.querySelector("[data-pageid]") ?? document.body;
  if (!__instances__.has(__visit__)) __instances__.set(__visit__, __createInstance__(__s__, __visit__));
}
