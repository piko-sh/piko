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

// Package orders demonstrates encoding and reading Periwinkle order frames.
package orders

import (
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko"
	"piko.sh/piko/wdk/schema"

	"testmodule/schemas/order"
)

var (
	// errFrameNotWritten is returned when an order cannot be encoded.
	errFrameNotWritten = errors.New("encoding the order frame")
)

// RoundTripAction returns order details after a Periwinkle round trip.
type RoundTripAction struct {
	piko.ActionMetadata
}

// RoundTripInput holds the order details from the form.
type RoundTripInput struct {
	// Customer is the name on the order, up to 200 characters.
	Customer string `json:"customer" validate:"required,min=1,max=200"`

	// SKU is the product code of the single order line, up to 64 characters.
	SKU string `json:"sku" validate:"required,min=1,max=64"`

	// Quantity is the number of items on the order line, from 1 to 10,000.
	Quantity uint32 `json:"quantity" validate:"required,min=1,max=10000"`
}

// RoundTripResponse holds the decoded order details and frame size.
type RoundTripResponse struct {
	// Customer names the customer on the decoded order.
	Customer string `json:"customer"`

	// Line combines the quantity and SKU of the first order line, if present.
	Line string `json:"line"`

	// State names the decoded order status.
	State string `json:"state"`

	// FrameBytes measures the encoded frame in bytes.
	FrameBytes int `json:"frameBytes"`
}

// Call encodes a paid order with a checksum and reads it back using network limits.
//
// Takes input (RoundTripInput) which supplies the customer and order line.
//
// Returns RoundTripResponse which contains the decoded details and frame size.
// Returns error which wraps the encoding or verification failure.
func (RoundTripAction) Call(input RoundTripInput) (RoundTripResponse, error) {
	value := order.Order{
		ID:       1,
		Customer: input.Customer,
		State:    order.StatusPaid,
		Lines:    []order.Line{{SKU: input.SKU, Quantity: input.Quantity}},
	}
	frame, err := order.EncodeOrder(nil, &value, wire.WithChecksum(true))
	if err != nil {
		return RoundTripResponse{}, fmt.Errorf("%w: %w", errFrameNotWritten, err)
	}

	view, err := order.OpenOrder(frame, schema.NetworkLimits())
	if err != nil {
		return RoundTripResponse{}, fmt.Errorf("opening the order frame: %w", err)
	}
	decoded := view.Decode()
	response := RoundTripResponse{
		Customer:   decoded.Customer,
		Line:       "",
		State:      decoded.State.String(),
		FrameBytes: len(frame),
	}
	if len(decoded.Lines) > 0 {
		response.Line = fmt.Sprintf("%d x %s", decoded.Lines[0].Quantity, decoded.Lines[0].SKU)
	}
	return response, nil
}
