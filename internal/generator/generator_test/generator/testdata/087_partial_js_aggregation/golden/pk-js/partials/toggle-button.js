import { _createPKContext, getGlobalPageContext } from "/_piko/dist/ppframework.core.es.js";
const __instances__ = /* @__PURE__ */ new WeakMap();
export const __PARTIAL_ID__ = "partials_toggle_button_16eaf585";
function __getScope__(e) {
  const t = e?.currentTarget ?? e?.target;
  if (!(t instanceof Element)) return document.body;
  return t.closest("[partial_name='toggle-button']") ?? t.closest("[partial_name]") ?? t.closest("[data-pageid]") ?? document.body;
}
async function __getInstance__(e) {
  const s = __getScope__(e);
  if (!__instances__.has(s)) __instances__.set(s, __createInstance__(s));
  return __instances__.get(s);
}
async function __createInstance__(__scope__) {
  const pk = _createPKContext(__scope__);
  function toggle() {
    const content = document.querySelector(".toggle-content");
    if (content) {
      content.classList.toggle("visible");
    }
  }
  return { toggle };
}
export async function toggle(event, ...args) {
  return (await __getInstance__(event)).toggle(...args);
}
getGlobalPageContext().setExports({ toggle });
{
  const __s__ = document.querySelector("[partial_name='toggle-button']") ?? document.querySelector("[data-pageid]") ?? document.body;
  if (!__instances__.has(__s__)) __instances__.set(__s__, __createInstance__(__s__));
}
export function __reinit__() {
  const __s__ = document.querySelector("[partial_name='toggle-button']") ?? document.querySelector("[data-pageid]") ?? document.body;
  if (!__instances__.has(__s__)) __instances__.set(__s__, __createInstance__(__s__));
}
