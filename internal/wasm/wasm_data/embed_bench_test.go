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

//go:build bench

package wasm_data_test

import (
	"testing"

	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/wasm/wasm_data"
)

type stdlibOpener struct {
	open func(b *testing.B) inspector_domain.PackageSet
	name string
}

func stdlibOpeners() []stdlibOpener {
	return []stdlibOpener{
		{name: "mode=eager", open: func(b *testing.B) inspector_domain.PackageSet {
			typeData, err := inspector_adapters.DecodeTypeData(wasm_data.StdlibBundle)
			if err != nil {
				b.Fatal(err)
			}
			return inspector_domain.NewPackageSet(typeData)
		}},
		{name: "mode=lazy", open: func(b *testing.B) inspector_domain.PackageSet {
			packages, err := inspector_adapters.OpenEmbeddedTypeData(wasm_data.StdlibBundle)
			if err != nil {
				b.Fatal(err)
			}
			return packages
		}},
	}
}

func answerHover(b *testing.B, packages inspector_domain.PackageSet) {
	b.Helper()
	pkg, ok := packages.Lookup("net/http")
	if !ok {
		b.Fatal("net/http is missing")
	}
	if _, found := pkg.NamedTypes["Request"]; !found {
		b.Fatal("net/http.Request is missing")
	}
}

func BenchmarkStdlibOpen(b *testing.B) {
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = opener.open(b)
			}
		})
	}
}

func BenchmarkStdlibOpenToFirstAnswer(b *testing.B) {
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				answerHover(b, opener.open(b))
			}
		})
	}
}

func BenchmarkStdlibColdHover(b *testing.B) {
	const batch = 16
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			b.ReportAllocs()
			var fresh []inspector_domain.PackageSet
			for range b.N {
				if len(fresh) == 0 {
					b.StopTimer()
					fresh = make([]inspector_domain.PackageSet, batch)
					for index := range fresh {
						fresh[index] = opener.open(b)
					}
					b.StartTimer()
				}
				answerHover(b, fresh[len(fresh)-1])
				fresh = fresh[:len(fresh)-1]
			}
		})
	}
}

func BenchmarkStdlibWarmLookup(b *testing.B) {
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			packages := opener.open(b)
			answerHover(b, packages)
			b.ReportAllocs()
			for b.Loop() {
				answerHover(b, packages)
			}
		})
	}
}

func BenchmarkStdlibTypeScan(b *testing.B) {
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			packages := opener.open(b)
			b.ReportAllocs()
			for b.Loop() {
				found := 0
				for _, handle := range packages.Handles() {
					if handle.Name() == "http" && handle.HasNamedType("Request") {
						found++
					}
				}
				if found != 1 {
					b.Fatalf("found %d packages declaring http.Request", found)
				}
			}
		})
	}
}

func BenchmarkStdlibMaterialiseAll(b *testing.B) {
	for _, opener := range stdlibOpeners() {
		b.Run(opener.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				count := 0
				for range opener.open(b).All() {
					count++
				}
				if count == 0 {
					b.Fatal("no packages")
				}
			}
		})
	}
}
