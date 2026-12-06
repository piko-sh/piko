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

package products

import (
	"time"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"
	"piko.sh/piko/wdk/maths"

	"testmodule/db/generated"
)

// CreateAction handles adding a new product to the database.
//
// The struct name determines how the action is called from the template:
//
//	action.products.Create($form)
//	       --------  ------
//	       package   struct name minus "Action" suffix
type CreateAction struct {
	piko.ActionMetadata
}

// CreateInput defines the data the action expects to receive.
//
// The json tags map HTML form field names to struct fields. When the form is submitted,
// Piko deserialises the form data using these tags.
type CreateInput struct {
	Name     string  `json:"name" validate:"required,min=1,max=255"`
	Category string  `json:"category" validate:"required,min=1,max=100"`
	Price    float64 `json:"price" validate:"required,gt=0"`
}

// CreateResponse defines the data returned after a successful creation.
type CreateResponse struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

// Call inserts a new product into the database and returns its ID and name.
func (a CreateAction) Call(input CreateInput) (CreateResponse, error) {
	conn, err := db.GetDatabaseConnection("analytics")
	if err != nil {
		return CreateResponse{}, err
	}

	queries := generated.New(conn)
	row, err := queries.CreateProduct(a.Ctx(), generated.CreateProductParams{
		Name:      input.Name,
		Category:  input.Category,
		Price:     maths.NewDecimalFromFloat(input.Price),
		CreatedAt: time.Now().Unix(),
	})
	if err != nil {
		return CreateResponse{}, err
	}

	return CreateResponse{
		ID:   row.ID,
		Name: row.Name,
	}, nil
}
