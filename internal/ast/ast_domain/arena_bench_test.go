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

package ast_domain

import (
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
)

const (
	requestGarbageBytes = 64 * 1024
	idlePageNodes       = 1500
	idlePageWriters     = 1800
)

var (
	benchmarkArenaSink atomic.Pointer[[]byte]
)

func fillArena(arena *RenderArena, nodes, writers int) {
	for range nodes {
		node := arena.GetNode()
		node.TagName = "div"
	}
	for range writers {
		dw := arena.GetDirectWriter()
		dw.AppendString("x")
	}
}

func benchmarkArenaRender(b *testing.B, nodes, writers int) {
	ResetArenaPool()
	b.Cleanup(ResetArenaPool)
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		var garbage []byte
		for pb.Next() {
			arena := GetArena()
			fillArena(arena, nodes, writers)
			garbage = make([]byte, requestGarbageBytes)
			PutArena(arena)
		}
		benchmarkArenaSink.Store(&garbage)
	})
}

func BenchmarkArenaRender(b *testing.B) {
	pages := []struct {
		nodes   int
		writers int
	}{
		{nodes: 200, writers: 250},
		{nodes: 1500, writers: 1800},
		{nodes: 5000, writers: 6000},
	}
	for _, page := range pages {
		b.Run("nodes="+strconv.Itoa(page.nodes), func(b *testing.B) {
			benchmarkArenaRender(b, page.nodes, page.writers)
		})
	}
}

func BenchmarkArenaRenderAfterIdle(b *testing.B) {
	ResetArenaPool()
	b.Cleanup(ResetArenaPool)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		runtime.GC()
		runtime.GC()
		b.StartTimer()
		arena := GetArena()
		fillArena(arena, idlePageNodes, idlePageWriters)
		PutArena(arena)
	}
}
