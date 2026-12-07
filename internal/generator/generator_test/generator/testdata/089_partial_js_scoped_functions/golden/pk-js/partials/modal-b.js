import { _createPKContext, getGlobalPageContext } from "/_piko/dist/ppframework.core.es.js";
const __instances__ = /* @__PURE__ */ new WeakMap();
export const __PARTIAL_ID__ = "partials_modal_b_d21b688d";
function __getScope__(e) {
  const t = e?.currentTarget ?? e?.target;
  if (!(t instanceof Element)) return document.body;
  return t.closest("[partial_name='modal-b']") ?? t.closest("[partial_name]") ?? t.closest("[data-pageid]") ?? document.body;
}
async function __getInstance__(e) {
  const s = __getScope__(e);
  if (!__instances__.has(s)) __instances__.set(s, __createInstance__(s));
  return __instances__.get(s);
}
async function __createInstance__(__scope__) {
  const pk = _createPKContext(__scope__);
  function open() {
    const statusEl = document.getElementById("modal-b-status");
    if (statusEl) {
      statusEl.textContent = "Modal B is OPEN!";
      statusEl.classList.add("open");
    }
    console.log("modal-b open() was called");
  }
  return { open };
}
export async function open(event, ...args) {
  return (await __getInstance__(event)).open(...args);
}
getGlobalPageContext().setExports({ open });
{
  const __s__ = document.querySelector("[partial_name='modal-b']") ?? document.querySelector("[data-pageid]") ?? document.body;
  if (!__instances__.has(__s__)) __instances__.set(__s__, __createInstance__(__s__));
}
export function __reinit__() {
  const __s__ = document.querySelector("[partial_name='modal-b']") ?? document.querySelector("[data-pageid]") ?? document.body;
  if (!__instances__.has(__s__)) __instances__.set(__s__, __createInstance__(__s__));
}
