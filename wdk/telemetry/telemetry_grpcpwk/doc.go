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

// Package telemetry_grpcpwk streams batches of Piko telemetry to a gRPC server.
//
// Client queues batches without waiting for the server and drops batches when the queue
// is full. The server receives verified Periwinkle frames and sends a single IngestAck
// when the client closes its side of the stream.
//
// Both peers must use the v2 service and the x-piko-telemetry-pwk codec. Clients using
// the v1 service receive Unimplemented from a v2-only server.
package telemetry_grpcpwk
