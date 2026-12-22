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

package compiler_domain_test

import (
	"context"
	"testing"

	"piko.sh/piko/aot/aotgen"
	"piko.sh/piko/internal/bootstrap"
	"piko.sh/piko/internal/compiler/compiler_domain"
)

// BenchmarkCompileSFC compiles the same component with web and native generator settings.
func BenchmarkCompileSFC(b *testing.B) {
	compiler := compiler_domain.NewSFCCompiler("", nil)
	run := func(b *testing.B, ctx context.Context) {
		b.ReportAllocs()
		for b.Loop() {
			if _, err := compiler.CompileSFC(ctx, "bench-component.pkc", compiler_domain.BenchComponent); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.Run("capture=off", func(b *testing.B) { run(b, b.Context()) })
	b.Run("capture=on", func(b *testing.B) {
		container := bootstrap.NewContainer(aotgen.Option())
		container.GetServerConfig().Paths.BaseDir = new(b.TempDir())
		ctx, finish := bootstrap.BuildExtension(container).BeginGeneration(b.Context())
		defer finish()
		run(b, ctx)
	})
}
