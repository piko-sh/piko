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

package gsclient

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// ShimInfo identifies the compiled product a binding module loads.
type ShimInfo struct {
	// SourcePath names the host file, for the header comment.
	SourcePath string

	// Tag is the custom element name; empty for a page.
	Tag string

	// Generation is the product's content address.
	Generation string

	// Target is the browser target, "js" or "wasm-browser".
	Target string

	// Package is the goscript package path.
	Package string

	// EntryURL is the URL of the package's entry module.
	EntryURL string
}

// shimEvent turns a DOM event into the pkc.Event record.
const shimEvent = `const $gsEvent = (e: any): Record<string, unknown> => {
    const target = e?.target ?? {};
    const detail = e?.detail;
    let text = "";
    if (detail !== undefined && detail !== null) {
        try { text = typeof detail === "string" ? detail : JSON.stringify(detail); } catch { text = String(detail); }
    }
    return {
        type: String(e?.type ?? ""),
        value: typeof target.value === "string" ? target.value : "",
        checked: target.checked === true,
        key: typeof e?.key === "string" ? e.key : "",
        detail: text,
    };
};
`

// shimSpan records a span in piko's shared tracer when tracing is on, without importing
// it, so the binding works whichever bundle loaded the tracer.
const shimSpan = `const $gsSpan = (name: string, detail: string): (() => void) | undefined => {
    const tracer = (globalThis as any)[Symbol.for("piko.debug.trace.runtime/1")]?.active;
    if (!tracer) {
        return undefined;
    }
    const start = performance.now();
    const context = tracer.captureContext() ?? null;
    return () => tracer.recordSpan(name, performance.now() - start, detail, context);
};
`

// ComponentShim returns the TypeScript module piko compiles in place of a component's
// lang="gs" script. It declares the template's reactive state from the State struct,
// creates the GoScript instance when the element connects, forwards handlers and
// lifecycle hooks to it, copies State() back after each call, and installs the
// Symbol.for("piko.debug.gs") hook that inspection tools read.
func ComponentShim(descriptor *Descriptor, info ShimInfo) string {
	var b strings.Builder
	writeShimHeader(&b, info)
	fmt.Fprintf(&b, "import { create as $gsCreate } from %s;\n", quote(info.EntryURL))
	b.WriteString("const state = {\n")
	for _, field := range descriptor.Fields {
		fmt.Fprintf(&b, "    %s: %s as %s,\n", propertyKey(field.JSName), field.Zero, field.TSType)
	}
	b.WriteString("};\n")
	fmt.Fprintf(&b, "const $gsInfo = Object.freeze(%s);\n", infoJSON(descriptor, info))
	b.WriteString("let $gs: any = null;\nlet $gsLast: Record<string, unknown> = {};\n")
	b.WriteString(shimSpan)
	b.WriteString(shimEvent)
	if descriptor.HasStateMethod {
		b.WriteString(`const $gsSync = (): void => {
    if ($gs === null) {
        return;
    }
    const next = $gs.state();
    $gsLast = next;
    for (const key of Object.keys(next)) {
        if ((state as any)[key] !== next[key]) {
            (state as any)[key] = next[key];
        }
    }
};
`)
	} else {
		b.WriteString("const $gsSync = (): void => {};\n")
	}
	fmt.Fprintf(&b, `const $gsCall = (name: string, run: () => void): void => {
    if ($gs === null) {
        return;
    }
    const end = $gsSpan("gs." + name, %s);
    try {
        run();
    } finally {
        $gsSync();
        end?.();
    }
};
`, quote(info.Tag))
	b.WriteString("const $gsProps = (): Record<string, unknown> => ({")
	for index, field := range descriptor.Fields {
		if index > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s: (state as any)[%s]", propertyKey(field.JSName), quote(field.JSName))
	}
	b.WriteString("});\n")
	fmt.Fprintf(&b, `const $gsContext = {
    tag: %[1]s,
    invalidate(): void {
        $gsSync();
    },
    emit(name: string, detail: string): void {
        (globalThis as any)[Symbol.for("piko.debug.trace.runtime/1")]?.active?.recordSpan("gs.emit", 0, %[1]s + " " + name);
        pkc.dispatchEvent(new CustomEvent(name, {detail, bubbles: true, composed: true}));
    },
    ref(name: string): unknown {
        return pkc.refs[name] ?? null;
    },
    attr(name: string): string {
        return pkc.getAttribute(name) ?? "";
    },
    log(message: string): void {
        console.log(%[1]s + ":", message);
    },
};
`, quote(info.Tag))
	b.WriteString(`const $gsDebug = (): Record<string, unknown> => {
    let current: unknown = null;
    let error: string | undefined;
    if ($gs !== null && typeof $gs.state === "function") {
        try {
            const raw = $gs.state();
            const copy: Record<string, unknown> = {};
            for (const key of Object.keys(raw).slice(0, 64)) {
                const value = raw[key];
                copy[key] = typeof value === "string" && value.length > 256 ? value.slice(0, 256) : (typeof value === "bigint" ? value.toString() : value);
            }
            current = copy;
        } catch (cause) {
            error = String(cause);
        }
    }
    return {schema: "piko.gs.debug/1", info: $gsInfo, live: $gs !== null, state: current, error};
};
`)
	createArgs := "$gsContext"
	if descriptor.CreateTakesState {
		createArgs += ", $gsProps()"
	}
	fmt.Fprintf(&b, `pkc.onConnected(() => {
    if ($gs === null) {
        const end = $gsSpan("gs.create", %s);
        try {
            $gs = $gsCreate(%s);
        } finally {
            end?.();
        }
        (pkc as any)[Symbol.for("piko.debug.gs")] = $gsDebug;
    }
    $gsSync();
`, quote(info.Tag), createArgs)
	if descriptor.HasLifecycle(LifecycleConnected) {
		b.WriteString("    $gsCall(\"connected\", () => $gs.connected());\n")
	}
	b.WriteString("});\n")
	if descriptor.HasLifecycle(LifecycleDisconnected) {
		b.WriteString("pkc.onDisconnected(() => {\n    $gsCall(\"disconnected\", () => $gs.disconnected());\n});\n")
	}
	if descriptor.HasLifecycle(LifecycleSetProps) || descriptor.HasLifecycle(LifecycleUpdated) {
		b.WriteString("pkc.onUpdated(() => {\n")
		if descriptor.HasLifecycle(LifecycleSetProps) {
			b.WriteString(`    const props = $gsProps();
    if (Object.keys(props).some((key) => props[key] !== $gsLast[key])) {
        $gsCall("setProps", () => $gs.setProps(props));
    }
`)
		}
		if descriptor.HasLifecycle(LifecycleUpdated) {
			b.WriteString("    $gsCall(\"updated\", () => $gs.updated());\n")
		}
		b.WriteString("});\n")
	}
	for _, handler := range descriptor.Handlers {
		argument := ""
		if handler.TakesEvent {
			argument = "$gsEvent(e)"
		}
		fmt.Fprintf(&b, "function %s(e?: Event): void {\n    $gsCall(%s, () => $gs.%s(%s));\n}\n",
			handler.JSName, quote(handler.JSName), handler.JSName, argument)
	}
	return b.String()
}

// PageShim returns the TypeScript piko compiles in place of a page's lang="gs" script:
// one exported function per exported GoScript function, so p-on attributes reach them
// and the handler validation sees them.
func PageShim(descriptor *Descriptor, info ShimInfo) string {
	var b strings.Builder
	writeShimHeader(&b, info)
	// A page script runs inside piko's per-visit factory, where a static import cannot
	// go, so the product is imported dynamically; the module map loads it once. The
	// helpers sit in one object so the page's handler scan sees only the handlers.
	fmt.Fprintf(&b, "const $gsModule: Promise<any> = import(%s);\n", quote(info.EntryURL))
	b.WriteString("const $gsPage = {\n    span: " + strings.TrimSuffix(strings.TrimPrefix(shimSpan, "const $gsSpan = "), ";\n") + ",\n")
	b.WriteString("    event: " + strings.TrimSuffix(strings.TrimPrefix(shimEvent, "const $gsEvent = "), ";\n") + ",\n};\n")
	detail := path.Base(filepath.ToSlash(info.SourcePath))
	for _, handler := range descriptor.Handlers {
		argument := ""
		if handler.TakesEvent {
			argument = "$gsPage.event(e)"
		}
		fmt.Fprintf(&b, `export async function %[1]s(e?: Event): Promise<void> {
    const product = await $gsModule;
    const end = $gsPage.span("gs.%[1]s", %[3]s);
    try {
        product.%[1]s(%[2]s);
    } finally {
        end?.();
    }
}
`, handler.JSName, argument, quote(detail))
	}
	return b.String()
}

// writeShimHeader writes the generated-file comment.
func writeShimHeader(b *strings.Builder, info ShimInfo) {
	fmt.Fprintf(b, "// Generated by piko from the lang=\"gs\" script of %s (goscript generation %s, target %s). Do not edit.\n",
		info.SourcePath, info.Generation, info.Target)
}

// infoJSON is the frozen description the debug hook returns.
func infoJSON(descriptor *Descriptor, info ShimInfo) string {
	handlers := make([]string, 0, len(descriptor.Handlers))
	for _, handler := range descriptor.Handlers {
		handlers = append(handlers, handler.JSName)
	}
	fields := make([]map[string]string, 0, len(descriptor.Fields))
	for _, field := range descriptor.Fields {
		fields = append(fields, map[string]string{"name": field.JSName, "go": field.Name + " " + field.GoType, "ts": field.TSType})
	}
	lifecycle := make([]string, 0, len(descriptor.Lifecycle))
	for _, name := range []string{LifecycleConnected, LifecycleDisconnected, LifecycleUpdated, LifecycleSetProps} {
		if descriptor.HasLifecycle(name) {
			lifecycle = append(lifecycle, LowerCamel(name))
		}
	}
	data, _ := json.Marshal(map[string]any{
		"lang": "gs", "tag": info.Tag, "source": info.SourcePath, "generation": info.Generation,
		"target": info.Target, "package": info.Package, "entry": info.EntryURL,
		"type": descriptor.ComponentType, "fields": fields, "handlers": handlers, "lifecycle": lifecycle,
	})
	return string(data)
}

// propertyKey writes name as an object key, quoted when it is not an identifier.
func propertyKey(name string) string {
	if isIdentifier(name) {
		return name
	}
	return quote(name)
}

// quote returns a JavaScript string literal.
func quote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}
