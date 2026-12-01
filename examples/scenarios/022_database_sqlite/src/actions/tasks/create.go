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

package tasks

import (
	"time"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"

	"testmodule/db/generated"
)

// CreateAction handles adding a new task to the database.
//
// The struct name determines how the action is called from the template:
//
//	action.tasks.Create($form)
//	       --+--  --+--
//	       package  struct name minus "Action" suffix
type CreateAction struct {
	piko.ActionMetadata
}

// CreateInput defines the data the action expects to receive.
//
// The json tags map HTML form field names to struct fields. When the form is submitted,
// Piko deserialises the form data using these tags.
type CreateInput struct {
	Title string `json:"title" validate:"required,min=1,max=500"`
}

// CreateResponse defines the data returned after a successful creation.
type CreateResponse struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// Call inserts a new task into the database and returns its ID and title.
func (a CreateAction) Call(input CreateInput) (CreateResponse, error) {
	conn, err := db.GetDatabaseConnection("tasks")
	if err != nil {
		return CreateResponse{}, err
	}

	queries := generated.New(conn)
	row, err := queries.CreateTask(a.Ctx(), generated.CreateTaskParams{
		Title:     input.Title,
		CreatedAt: int32(time.Now().Unix()),
	})
	if err != nil {
		return CreateResponse{}, err
	}

	return CreateResponse{
		ID:    row.ID,
		Title: row.Title,
	}, nil
}
