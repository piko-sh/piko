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

package monitoring_transport_grpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/monitoring/monitoring_domain"
	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

type mockGoScriptInspector struct {
	err        error
	components []monitoring_domain.GoScriptComponent
}

func (m *mockGoScriptInspector) ListGoScriptComponents(context.Context) ([]monitoring_domain.GoScriptComponent, error) {
	return m.components, m.err
}

func TestGoScriptInspectorService_ListGoScriptComponents(t *testing.T) {
	t.Parallel()

	updated := time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	service := NewGoScriptInspectorService(&mockGoScriptInspector{components: []monitoring_domain.GoScriptComponent{{
		Updated: updated, Source: "components/pp-counter.pkc", Tag: "pp-counter", Kind: "component",
		Generation: "generation-abc", Target: "wasm-browser", Package: "piko/c", Diagnostics: []string{"d"},
		Explain: []string{"e"}, UsesWasm: true,
	}}})
	response, err := service.ListGoScriptComponents(context.Background(), &pb.ListGoScriptComponentsRequest{})
	require.NoError(t, err)
	require.Len(t, response.GetComponents(), 1)
	c := response.GetComponents()[0]
	require.Equal(t, "pp-counter", c.GetTag())
	require.Equal(t, "generation-abc", c.GetGeneration())
	require.Equal(t, "wasm-browser", c.GetTarget())
	require.Equal(t, []string{"d"}, c.GetDiagnostics())
	require.Equal(t, []string{"e"}, c.GetExplain())
	require.True(t, c.GetUsesWasm())
	require.Equal(t, updated.UnixMilli(), c.GetUpdatedUnixMs())

	failing := NewGoScriptInspectorService(&mockGoScriptInspector{err: errors.New("boom")})
	_, err = failing.ListGoScriptComponents(context.Background(), &pb.ListGoScriptComponentsRequest{})
	require.Error(t, err)
}
