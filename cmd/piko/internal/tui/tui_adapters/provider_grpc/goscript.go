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

package provider_grpc

import (
	"context"
	"fmt"
	"time"

	"piko.sh/piko/cmd/piko/internal/tui/tui_domain"
	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

// GoScriptInspector adapts the gRPC GoScriptInspectorService to the
// tui_domain.GoScriptInspector port.
type GoScriptInspector struct {
	// conn is the shared gRPC connection used for all RPCs.
	conn *Connection
}

// NewGoScriptInspector constructs a GoScriptInspector backed by conn.
//
// Takes conn (*Connection) which is the shared gRPC connection.
//
// Returns *GoScriptInspector ready to expose via the port.
func NewGoScriptInspector(conn *Connection) *GoScriptInspector {
	return &GoScriptInspector{conn: conn}
}

// Name reports the provider identifier.
//
// Returns string which is the inspector identifier.
func (*GoScriptInspector) Name() string { return "grpc-goscript" }

// Health checks the underlying gRPC connection.
//
// Returns error when the health probe fails.
func (p *GoScriptInspector) Health(ctx context.Context) error {
	_, err := p.conn.healthClient.GetHealth(ctx, &pb.GetHealthRequest{})
	if err != nil {
		return fmt.Errorf("checking goscript inspector health: %w", err)
	}
	return nil
}

// Close is a no-op; the connection is owned by the parent.
//
// Returns error which is always nil.
func (*GoScriptInspector) Close() error { return nil }

// ListComponents fetches the app's lang="gs" scripts.
//
// Returns []tui_domain.GoScriptComponent which is the list.
// Returns error when the RPC fails.
func (p *GoScriptInspector) ListComponents(ctx context.Context) ([]tui_domain.GoScriptComponent, error) {
	response, err := p.conn.goscriptClient.ListGoScriptComponents(ctx, &pb.ListGoScriptComponentsRequest{})
	if err != nil {
		return nil, fmt.Errorf("listing goscript components: %w", translateRPCError(err))
	}
	out := make([]tui_domain.GoScriptComponent, 0, len(response.GetComponents()))
	for _, c := range response.GetComponents() {
		var updated time.Time
		if ms := c.GetUpdatedUnixMs(); ms != 0 {
			updated = time.UnixMilli(ms).UTC()
		}
		out = append(out, tui_domain.GoScriptComponent{
			Updated: updated, Source: c.GetSource(), Tag: c.GetTag(), Kind: c.GetKind(), Generation: c.GetGeneration(),
			Target: c.GetTarget(), Package: c.GetPackage(), Entry: c.GetEntry(), NativeModule: c.GetNativeModule(),
			Diagnostics: c.GetDiagnostics(), Explain: c.GetExplain(), UsesWasm: c.GetUsesWasm(),
		})
	}
	return out, nil
}
