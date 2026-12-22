// SPDX-License-Identifier: Apache-2.0
package aot

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeVersions(t *testing.T) {
	e := Entry{Path: "scripts/main.js", SHA256: strings.Repeat("a", 64), Size: 1, Origin: OriginApp}
	for _, schema := range []string{SchemaV1, SchemaV2} {
		m := Manifest{Schema: schema, Entries: []Entry{e}}
		if schema == SchemaV2 {
			m.Build = Build{Release: "r1", PikoVersion: "test"}
			m.Entries[0].Types = "aot/types/main.aot-types"
			m.Entries[0].TypesSHA256 = strings.Repeat("b", 64)
		}
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Decode(strings.NewReader(string(data)), Limits{MaxBytes: int64(len(data)), MaxEntries: 1})
		if err != nil || got.Schema != schema || got.Build != m.Build || len(got.Entries) != 1 || got.Entries[0] != m.Entries[0] {
			t.Fatalf("%s: %+v, %v", schema, got, err)
		}
	}
}

func TestDecodeV3Kinds(t *testing.T) {
	m := Manifest{Schema: Schema, Build: Build{Release: "r1", PikoVersion: "test"}, Entries: []Entry{
		{Path: "main.js", Kind: KindScript, MediaType: MediaTypeScript, SHA256: strings.Repeat("a", 64), Size: 1, Origin: OriginApp},
		{Path: "lines.wasm", Kind: KindWasm, MediaType: MediaTypeWasm, SHA256: strings.Repeat("b", 64), Size: 305, Origin: OriginApp,
			ABI: "lines.wasm.h", ABISHA256: strings.Repeat("c", 64), Imports: "lines.wasm.imports.json", ImportsSHA256: strings.Repeat("d", 64)},
	}}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(strings.NewReader(string(data)), Limits{})
	if err != nil || len(got.Entries) != 2 || got.Entries[0] != m.Entries[0] || got.Entries[1] != m.Entries[1] {
		t.Fatalf("%+v, %v", got, err)
	}
	if got.Entries[0].IsWasm() || !got.Entries[1].IsWasm() {
		t.Fatalf("kinds: %q %q", got.Entries[0].EntryKind(), got.Entries[1].EntryKind())
	}
	if (Entry{}).EntryKind() != KindScript {
		t.Fatal("an entry without a kind is a script")
	}
}

func TestDecodeRejectsInvalidKinds(t *testing.T) {
	hash := strings.Repeat("a", 64)
	wrap := func(schema, entry string) string {
		return `{"schema":"` + schema + `","build":{"release":"r","piko_version":"v"},"entries":[` + entry + `]}`
	}
	wasm := `{"path":"m.wasm","sha256":"` + hash + `","size":3,"kind":"wasm","media_type":"application/wasm"}`
	cases := map[string]string{
		"v2 wasm":               wrap(SchemaV2, wasm),
		"v3 missing kind":       wrap(Schema, `{"path":"m.js","sha256":"`+hash+`","size":3}`),
		"v3 unknown kind":       wrap(Schema, strings.Replace(wasm, `"kind":"wasm"`, `"kind":"elf"`, 1)),
		"v3 wasm media type":    wrap(Schema, strings.Replace(wasm, "application/wasm", "text/javascript", 1)),
		"v3 script media type":  wrap(Schema, `{"path":"m.js","sha256":"`+hash+`","size":3,"kind":"script"}`),
		"v3 wasm source map":    wrap(Schema, strings.Replace(wasm, `"size":3`, `"size":3,"source_map":"m.map","source_map_sha256":"`+hash+`"`, 1)),
		"v3 abi without hash":   wrap(Schema, strings.Replace(wasm, `"size":3`, `"size":3,"abi":"m.wasm.h"`, 1)),
		"v3 imports bad path":   wrap(Schema, strings.Replace(wasm, `"size":3`, `"size":3,"imports":"../i.json","imports_sha256":"`+hash+`"`, 1)),
		"v3 script with abi":    wrap(Schema, `{"path":"m.js","sha256":"`+hash+`","size":3,"kind":"script","media_type":"text/javascript","abi":"m.h","abi_sha256":"`+hash+`"}`),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(data), Limits{}); err == nil {
				t.Fatal("input accepted")
			}
		})
	}
}

func TestDecodeRejectsInvalidInputs(t *testing.T) {
	entry := `{"path":"main.js","sha256":"` + strings.Repeat("a", 64) + `","size":3}`
	valid := `{"schema":"piko.aot/1","entries":[` + entry + `]}`
	cases := []struct {
		name, data string
		limits     Limits
	}{
		{"schema", strings.Replace(valid, SchemaV1, "future/1", 1), Limits{}},
		{"missing build", strings.Replace(valid, SchemaV1, Schema, 1), Limits{}},
		{"byte limit", valid, Limits{MaxBytes: int64(len(valid) - 1)}},
		{"entry limit", strings.Replace(valid, entry, entry+","+strings.Replace(entry, "main", "next", 1), 1), Limits{MaxEntries: 1}},
		{"invalid limits", valid, Limits{MaxBytes: -1}},
		{"trailing", valid + "{}", Limits{}},
		{"duplicate script", strings.Replace(valid, entry, entry+","+entry, 1), Limits{}},
		{"repeated entries", strings.Replace(valid, "[", "[],\"entries\":[", 1), Limits{}},
		{"script path", strings.Replace(valid, "main.js", "../main.js", 1), Limits{}},
		{"map hash", strings.Replace(valid, `"size":3`, `"source_map":"main.map"`, 1), Limits{}},
		{"missing types path", strings.Replace(valid, `"size":3`, `"types_sha256":"bad"`, 1), Limits{}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(tt.data), tt.limits); err == nil {
				t.Fatal("input accepted")
			}
		})
	}
}
