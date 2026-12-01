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

package orders

import (
	"fmt"
	"time"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/maths"

	"testmodule/db/generated"
)

// CreateAction handles placing a new order in the database.
//
// The struct name determines how the action is called from the template:
//
//	action.orders.Create($form)
//	       ------  ------
//	       package  struct name minus "Action" suffix
type CreateAction struct {
	piko.ActionMetadata
}

// CreateInput defines the data the action expects to receive.
//
// The json tags map HTML form field names to struct fields. When the form is submitted,
// Piko deserialises the form data using these tags.
type CreateInput struct {
	ProductID int32 `json:"product_id" validate:"required,gt=0"`
	Quantity  int32 `json:"quantity" validate:"required,gt=0"`
}

// CreateResponse defines the data returned after a successful order creation.
type CreateResponse struct {
	ID    int32   `json:"id"`
	Total float64 `json:"total"`
}

// Call looks up the product price, calculates the total from price x quantity, and
// inserts a new order into the database.
func (a CreateAction) Call(input CreateInput) (CreateResponse, error) {
	conn, err := db.GetDatabaseConnection("analytics")
	if err != nil {
		return CreateResponse{}, err
	}

	queries := generated.New(conn)

	// Fetch the product to get its price.
	product, err := queries.GetProduct(a.Ctx(), input.ProductID)
	if err != nil {
		return CreateResponse{}, fmt.Errorf("fetching product %d: %w", input.ProductID, err)
	}

	order, err := queries.CreateOrder(a.Ctx(), generated.CreateOrderParams{
		ProductID: input.ProductID,
		Quantity:  input.Quantity,
		Total:     orderTotal(product.Price, input.Quantity),
		OrderedAt: time.Now().Unix(),
	})
	if err != nil {
		return CreateResponse{}, err
	}

	total, err := order.Total.Float64()
	if err != nil {
		return CreateResponse{}, fmt.Errorf("reading order %d total: %w", order.ID, err)
	}

	return CreateResponse{
		ID:    order.ID,
		Total: total,
	}, nil
}

// orderTotal returns the exact total for a quantity of a product at its price.
func orderTotal(price maths.Decimal, quantity int32) maths.Decimal {
	return price.MultiplyInt(int64(quantity))
}
