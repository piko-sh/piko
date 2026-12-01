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
	"piko.sh/piko"
	"piko.sh/piko/wdk/db"

	"testmodule/db/generated"
)

// DeleteAction handles removing a task from the database.
//
// The struct name determines how the action is called from the template:
//
//	action.tasks.Delete({ id: 1 })
//	       --+--  --+---
//	       package  struct name minus "Action" suffix
type DeleteAction struct {
	piko.ActionMetadata
}

// DeleteInput defines the data the action expects to receive.
type DeleteInput struct {
	ID int64 `json:"id" validate:"required"`
}

// DeleteResponse is returned after a successful deletion. It is intentionally empty
// because the client reloads the page to reflect the change.
type DeleteResponse struct{}

// Call removes the specified task from the database.
func (a DeleteAction) Call(input DeleteInput) (DeleteResponse, error) {
	conn, err := db.GetDatabaseConnection("tasks")
	if err != nil {
		return DeleteResponse{}, err
	}

	queries := generated.New(conn)
	if err := queries.DeleteTask(a.Ctx(), input.ID); err != nil {
		return DeleteResponse{}, err
	}

	return DeleteResponse{}, nil
}
