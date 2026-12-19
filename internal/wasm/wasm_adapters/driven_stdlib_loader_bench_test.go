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

package wasm_adapters

import (
	"context"
	"strings"
	"testing"

	"piko.sh/piko/internal/wasm/wasm_data"
	"piko.sh/piko/internal/wasm/wasm_domain"
	"piko.sh/piko/internal/wasm/wasm_dto"
)

const (
	startupBenchmarkSource = `package main

import (
	"fmt"
	"net/http"
	"strings"
)

type Handler struct {
	Name string
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintln(w, strings.ToUpper(h.Name), r.URL.Path)
}

func main() {
	fmt.
}
`
	startupCompletionMarker = "\tfmt."
)

func startOrchestrator(b *testing.B) *wasm_domain.Orchestrator {
	b.Helper()
	loader := NewStdlibLoader(
		WithLoadFunc(func() ([]byte, error) { return wasm_data.StdlibBundle, nil }),
		WithDecoder(wasm_data.OpenStdlibPackages),
	)
	orchestrator := wasm_domain.NewOrchestrator(wasm_domain.WithStdlibLoader(loader))
	if err := orchestrator.Initialise(context.Background()); err != nil {
		b.Fatal(err)
	}
	return orchestrator
}

func startupCompletionPosition(b *testing.B) (line, column int) {
	b.Helper()
	offset := strings.Index(startupBenchmarkSource, startupCompletionMarker)
	if offset < 0 {
		b.Fatal("the completion marker is missing from the benchmark source")
	}
	before := startupBenchmarkSource[:offset]
	line = strings.Count(before, "\n") + 1
	column = offset - (strings.LastIndex(before, "\n") + 1) + len(startupCompletionMarker) + 1
	return line, column
}

func BenchmarkWASMStartupToFirstCompletion(b *testing.B) {
	line, column := startupCompletionPosition(b)
	b.ReportAllocs()
	for b.Loop() {
		orchestrator := startOrchestrator(b)
		response, err := orchestrator.GetCompletions(context.Background(), &wasm_dto.CompletionRequest{Source: startupBenchmarkSource, Line: line, Column: column})
		if err != nil || !response.Success || len(response.Items) == 0 {
			b.Fatalf("completion failed: %v %+v", err, response)
		}
	}
}

func BenchmarkWASMStartupToFirstAnalyse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		orchestrator := startOrchestrator(b)
		response, err := orchestrator.Analyse(context.Background(), &wasm_dto.AnalyseRequest{Sources: map[string]string{"main.go": startupBenchmarkSource}})
		if err != nil || response == nil {
			b.Fatalf("analyse failed: %v", err)
		}
	}
}

func BenchmarkWASMWarmAnalyse(b *testing.B) {
	orchestrator := startOrchestrator(b)
	request := &wasm_dto.AnalyseRequest{Sources: map[string]string{"main.go": startupBenchmarkSource}}
	if _, err := orchestrator.Analyse(context.Background(), request); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := orchestrator.Analyse(context.Background(), request); err != nil {
			b.Fatal(err)
		}
	}
}
