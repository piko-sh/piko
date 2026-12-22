/*
--- BEGIN AST DUMP ---

<div class="counter">
  <p id="count" [p-text: state.count] [p-class: {"negative": (state.count < 0)}] [p-ref: count] />
  <p id="label" [p-text: state.label] />
  <button id="decrement-btn" [Events: p-on:click.="decrement" {P: decrement}]>
    "-"
  </button>
  <button id="increment-btn" [Events: p-on:click.="increment" {P: increment}]>
    "+"
  </button>
  <input id="name" [Events: p-on:input.="rename" {P: rename}] />
</div>

--- END AST DUMP ---
*/

import { piko } from "/_piko/dist/ppframework.core.es.js";
import { PPElement, dom, makeReactive } from "/_piko/dist/ppframework.components.es.js";
import { action } from "/_piko/assets/pk-js/pk/actions.gen.js";
import { create as $gsCreate } from "/_piko/gs/<generation>/products/gs-counter/packages/piko.sh/app/testdata/01_counter/component/index.mjs";
;
(() => {
    function instance(contextParam) {
        const pkc = this;
        const $$initialState = {"count": 0, "label": ""};
        const state = makeReactive($$initialState, contextParam);
        const $gsInfo = Object.freeze({"entry": "/_piko/gs/<generation>/products/gs-counter/packages/piko.sh/app/testdata/01_counter/component/index.mjs", "fields": [{"go": "Count int32", "name": "count", "ts": "number"}, {"go": "Label string", "name": "label", "ts": "string"}], "generation": "<generation>", "handlers": ["increment", "decrement", "rename"], "lang": "gs", "lifecycle": ["connected"], "package": "piko.sh/app/testdata/01_counter/component", "source": "testdata/01_counter/component.pkc", "tag": "gs-counter", "target": "js", "type": "Counter"});
        let $gs = null;
        let $gsLast = {};
        const $gsSpan = (name, detail) => {
            const tracer = globalThis[Symbol.for("piko.debug.trace.runtime/1")]?.active;
            if (!tracer) {
                return undefined;
            }
            const start = performance.now();
            const context = tracer.captureContext() ?? null;
            return () => {
                return tracer.recordSpan(name, performance.now() - start, detail, context);
            };
        };
        const $gsEvent = (e) => {
            const target = e?.target ?? {};
            const detail = e?.detail;
            let text = "";
            if (detail !== undefined && detail !== null) {
                try {
                    text = typeof detail === "string" ? detail : JSON.stringify(detail);
                } catch {
                    text = String(detail);
                }
            }
            return {"type": String(e?.type ?? ""), "value": typeof target.value === "string" ? target.value : "", "checked": target.checked === true, "key": typeof e?.key === "string" ? e.key : "", "detail": text};
        };
        const $gsSync = () => {
            if ($gs === null) {
                return;
            }
            const next = $gs.state();
            $gsLast = next;
            for (const key of Object.keys(next)) {
                if (state[key] !== next[key]) {
                    state[key] = next[key];
                }
            }
        };
        const $gsCall = (name, run) => {
            if ($gs === null) {
                return;
            }
            const end = $gsSpan("gs." + name, "gs-counter");
            try {
                run();
            } finally {
                $gsSync();
                end?.();
            }
        };
        const $gsProps = () => {
            return {"count": state["count"], "label": state["label"]};
        };
        const $gsContext = {"tag": "gs-counter", "invalidate" () {
            $gsSync();
        }, "emit" (name, detail) {
            globalThis[Symbol.for("piko.debug.trace.runtime/1")]?.active?.recordSpan("gs.emit", 0, "gs-counter " + name);
            pkc.dispatchEvent(new CustomEvent(name, {"detail": detail, "bubbles": true, "composed": true}));
        }, "ref" (name) {
            return pkc.refs[name] ?? null;
        }, "attr" (name) {
            return pkc.getAttribute(name) ?? "";
        }, "log" (message) {
            console.log("gs-counter:", message);
        }};
        const $gsDebug = () => {
            let current = null;
            let error;
            if ($gs !== null && typeof $gs.state === "function") {
                try {
                    const raw = $gs.state();
                    const copy = {};
                    for (const key of Object.keys(raw).slice(0, 64)) {
                        const value = raw[key];
                        copy[key] = typeof value === "string" && value.length > 256 ? value.slice(0, 256) : typeof value === "bigint" ? value.toString() : value;
                    }
                    current = copy;
                } catch(cause) {
                    error = String(cause);
                }
            }
            return {"schema": "piko.gs.debug/1", "info": $gsInfo, "live": $gs !== null, "state": current, "error": error};
        };
        pkc.onConnected(() => {
            if ($gs === null) {
                const end = $gsSpan("gs.create", "gs-counter");
                try {
                    $gs = $gsCreate($gsContext, $gsProps());
                } finally {
                    end?.();
                }
                pkc[Symbol.for("piko.debug.gs")] = $gsDebug;
            }
            $gsSync();
            $gsCall("connected", () => {
                return $gs.connected();
            });
        });
        function increment(e) {
            $gsCall("increment", () => {
                return $gs.increment();
            });
        }
        function decrement(e) {
            $gsCall("decrement", () => {
                return $gs.decrement();
            });
        }
        function rename(e) {
            $gsCall("rename", () => {
                return $gs.rename($gsEvent(e));
            });
        }
        return {"state": state, "$$initialState": $$initialState, "$gsSpan": $gsSpan, "$gsEvent": $gsEvent, "$gsSync": $gsSync, "$gsCall": $gsCall, "$gsProps": $gsProps, "$gsDebug": $gsDebug, "increment": increment, "decrement": decrement, "rename": rename};
    }
    class GsCounterElement extends PPElement {
        constructor () {
            super();
            this._dir_click_decrement_evt_1 = (e) => {
                this.$$ctx.decrement.call(this, e);
            };
            this._dir_click_increment_evt_2 = (e) => {
                this.$$ctx.increment.call(this, e);
            };
            this._dir_input_rename_evt_3 = (e) => {
                this.$$ctx.rename.call(this, e);
            };
        }
        static get propTypes () {
            return {"count": {"type": "number"}, "label": {"type": "string"}};
        }
        static get defaultProps () {
            return {"count": 0, "label": ""};
        }
        connectedCallback () {
            if (!this.$$ctx) this.init(instance.call(this, this));
            super.connectedCallback();
        }
        renderVDOM () {
            return dom.el("div", "r.0", {"class": "counter"}, dom.frag("r.0_f", [dom.el("p", "r.0:0", {"_class": {"negative": this.$$ctx.state.count < 0}, "_ref": "count", "id": "count"}, [dom.txt(String(this.$$ctx.state.count), "r.0:0:txt")]), dom.el("p", "r.0:1", {"id": "label"}, [dom.txt(String(this.$$ctx.state.label), "r.0:1:txt")]), dom.el("button", "r.0:2", {"id": "decrement-btn", "onClick": this._dir_click_decrement_evt_1}, dom.txt("-", "r.0:2:0")), dom.el("button", "r.0:3", {"id": "increment-btn", "onClick": this._dir_click_increment_evt_2}, dom.txt("+", "r.0:3:0")), dom.el("input", "r.0:4", {"id": "name", "onInput": this._dir_input_rename_evt_3}, null)]));
        }
    }
    customElements.define("gs-counter", GsCounterElement);
})();