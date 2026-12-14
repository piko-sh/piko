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

//go:build integration

package pwk_schemas_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/json"
	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/tests/integration/pwk_schemas/schemas/billing/invoice"
	"piko.sh/piko/tests/integration/pwk_schemas/schemas/events"
	"piko.sh/piko/tests/integration/pwk_schemas/schemas/order"
	"piko.sh/piko/wdk/schema"
)

func TestGeneratedPackage_SingleSchemaRoundTrip(t *testing.T) {
	value := order.Order{
		ID:       42,
		Customer: "Ada",
		State:    order.StatusPaid,
		Lines:    []order.Line{{SKU: "TEA-1", Quantity: 2}, {SKU: "MUG-7", Quantity: 1}},
	}
	frame, err := order.EncodeOrder(nil, &value, wire.WithChecksum(true))
	require.NoError(t, err)

	view, err := order.OpenOrder(frame, schema.PersistedLimits())
	require.NoError(t, err)
	assert.Equal(t, uint64(42), view.ID())
	assert.Equal(t, "Ada", view.Customer())
	assert.Equal(t, order.StatusPaid, view.State())
	require.Equal(t, 2, view.LinesLen())
	line := view.LinesAt(1)
	assert.Equal(t, "MUG-7", line.SKU())
	assert.Equal(t, value, view.Decode())
}

func TestGeneratedPackage_DirectoryPackageRoundTrip(t *testing.T) {
	value := invoice.Invoice{Number: "INV-7", TotalPence: 1299, Notes: new("paid by card")}
	frame, err := invoice.EncodeInvoice(nil, &value, wire.WithChecksum(true))
	require.NoError(t, err)

	view, err := invoice.OpenInvoice(frame, schema.NetworkLimits())
	require.NoError(t, err)
	assert.Equal(t, "INV-7", view.Number())
	assert.True(t, view.HasNotes())
	assert.Equal(t, value, view.Decode())
}

func TestGeneratedPackage_LineageReadsEveryRevision(t *testing.T) {
	older, err := events.EncodeEventV1(nil, &events.EventV1{ID: 7}, wire.WithChecksum(true))
	require.NoError(t, err)
	latest, err := events.EncodeEvent(nil, &events.Event{ID: "evt-8", Title: "Shipped"}, wire.WithChecksum(true))
	require.NoError(t, err)

	revision, _, err := events.DetectEventRevision(older, schema.PersistedLimits())
	require.NoError(t, err)
	assert.Equal(t, events.EventRevision(1), revision)

	var seen []string
	matcher := events.EventMatcher{
		OnV1: func(view events.EventV1View) error {
			seen = append(seen, "v1")
			assert.Equal(t, uint64(7), view.ID())
			return nil
		},
		OnV2: func(view events.EventV2View) error {
			seen = append(seen, "v2:"+view.Title())
			return nil
		},
	}
	require.NoError(t, events.MatchEvent(older, schema.PersistedLimits(), matcher))
	require.NoError(t, events.MatchEvent(latest, schema.PersistedLimits(), matcher))
	assert.Equal(t, []string{"v1", "v2:Shipped"}, seen)
}

func TestRuntimeInspectJSON_DecodesAGeneratedFrame(t *testing.T) {
	frame, err := order.EncodeOrder(nil, &order.Order{ID: 3, Customer: "Grace", State: order.StatusPending, Lines: nil})
	require.NoError(t, err)
	source, err := os.ReadFile(filepath.Join("schemas", "order.pwk"))
	require.NoError(t, err)
	parsed, err := periwinkle.ParseNamed("order.pwk", source)
	require.NoError(t, err)

	output, err := periwinkle.InspectJSON(parsed, frame, schema.EmbeddedLimits(), 0)
	require.NoError(t, err)
	require.True(t, json.ValidString(string(output)))
	assert.Contains(t, string(output), "Grace")
}

func TestGeneratedPackage_ErrorClassification(t *testing.T) {
	frame, err := order.EncodeOrder(nil, &order.Order{ID: 1, Customer: "Ada", State: order.StatusPending, Lines: nil}, wire.WithChecksum(true))
	require.NoError(t, err)

	truncated := frame[:len(frame)-8]
	_, err = order.OpenOrder(truncated, schema.PersistedLimits())
	require.Error(t, err)
	assert.True(t, schema.IsTruncated(truncated, err))

	invoiceFrame, err := invoice.EncodeInvoice(nil, &invoice.Invoice{Number: "INV-1", TotalPence: 1, Notes: nil}, wire.WithChecksum(true))
	require.NoError(t, err)
	_, err = order.OpenOrder(invoiceFrame, schema.CacheLimits())
	require.Error(t, err)
	assert.True(t, schema.IsSchemaMismatch(err))
	assert.False(t, schema.IsTruncated(invoiceFrame, err))
}
