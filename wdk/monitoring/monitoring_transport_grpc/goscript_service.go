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
	"fmt"

	"piko.sh/piko/internal/monitoring/monitoring_domain"
	pb "piko.sh/piko/wdk/monitoring/monitoring_api/gen"
)

// GoScriptInspectorService implements the gRPC GoScriptInspectorService: the app's
// lang="gs" scripts as the dev widget's GoScript tab shows them, for the inspector TUI.
type GoScriptInspectorService struct {
	pb.UnimplementedGoScriptInspectorServiceServer

	// inspector lists the scripts.
	inspector monitoring_domain.GoScriptInspector
}

// NewGoScriptInspectorService creates a new GoScriptInspectorService.
//
// Takes inspector (GoScriptInspector) which lists the scripts.
//
// Returns *GoScriptInspectorService which is ready to register.
func NewGoScriptInspectorService(inspector monitoring_domain.GoScriptInspector) *GoScriptInspectorService {
	return &GoScriptInspectorService{
		UnimplementedGoScriptInspectorServiceServer: pb.UnimplementedGoScriptInspectorServiceServer{},
		inspector: inspector,
	}
}

// ListGoScriptComponents answers every script with its generation, target, diagnostics
// and explain remarks.
//
// Returns *pb.ListGoScriptComponentsResponse which holds the scripts.
// Returns error when the catalogue cannot be read.
func (s *GoScriptInspectorService) ListGoScriptComponents(ctx context.Context, _ *pb.ListGoScriptComponentsRequest) (*pb.ListGoScriptComponentsResponse, error) {
	components, err := s.inspector.ListGoScriptComponents(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing goscript components: %w", err)
	}
	response := &pb.ListGoScriptComponentsResponse{Components: make([]*pb.GoScriptComponent, 0, len(components))}
	for i := range components {
		c := &components[i]
		var updated int64
		if !c.Updated.IsZero() {
			updated = c.Updated.UnixMilli()
		}
		response.Components = append(response.Components, &pb.GoScriptComponent{
			Source: c.Source, Tag: c.Tag, Kind: c.Kind, Generation: c.Generation, Target: c.Target,
			Package: c.Package, Entry: c.Entry, Integrity: c.Integrity, NativeModule: c.NativeModule,
			Diagnostics: c.Diagnostics, Explain: c.Explain, UsesWasm: c.UsesWasm, UpdatedUnixMs: updated,
		})
	}
	return response, nil
}
