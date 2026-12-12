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

package premailer

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"piko.sh/piko/internal/ast/ast_domain"
)

func benchEmailOptions() []Option {
	return []Option{
		WithExpandShorthands(true),
		WithMakeLeftoverImportant(true),
		WithKeepBangImportant(true),
		WithTheme(map[string]string{"c": "#112233", "bg": "#fefefe"}),
	}
}

func benchReferralEmail(b *testing.B) string {
	b.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "bench", "referral_programme.html"))
	if err != nil {
		b.Fatal(err)
	}
	return string(content)
}

func benchLargeSheetEmail() string {
	var css strings.Builder
	for index := range 120 {
		fmt.Fprintf(&css, ".c%d{color:var(--c);background:var(--bg);padding:%dpx;margin:2px 4px;border:1px solid #abcabc;font:14px/1.4 sans-serif;}\n", index, index%8)
	}
	css.WriteString("@media (max-width:600px){.c0{color:blue;}.c1{color:green;}}\n")

	var body strings.Builder
	for index := range 120 {
		fmt.Fprintf(&body, `<div class="c%d" style="margin:0">row %d</div>`, index%10, index)
	}
	return "<html><head><style>" + css.String() + "</style></head><body>" + body.String() + "</body></html>"
}

func runTransformBench(b *testing.B, html string, fresh bool) {
	b.Helper()
	b.ReportAllocs()
	iteration := 0
	for b.Loop() {
		source := html
		if fresh {
			iteration++
			source = strings.Replace(html, "<style>", "<style>/*"+strconv.Itoa(iteration)+"*/", 1)
		}
		tree, err := ast_domain.Parse(b.Context(), source, "bench.html", nil)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := New(tree, benchEmailOptions()...).Transform(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTransform_ReferralEmail(b *testing.B) {
	runTransformBench(b, benchReferralEmail(b), false)
}

func BenchmarkTransform_ReferralEmailFreshCSS(b *testing.B) {
	runTransformBench(b, benchReferralEmail(b), true)
}

func BenchmarkTransform_LargeSheet(b *testing.B) {
	runTransformBench(b, benchLargeSheetEmail(), false)
}

func BenchmarkTransform_LargeSheetFreshCSS(b *testing.B) {
	runTransformBench(b, benchLargeSheetEmail(), true)
}

func BenchmarkTransform_ReferralEmailParallel(b *testing.B) {
	html := benchReferralEmail(b)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			tree, err := ast_domain.Parse(b.Context(), html, "bench.html", nil)
			if err != nil {
				b.Error(err)
				return
			}
			if _, err := New(tree, benchEmailOptions()...).Transform(); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
