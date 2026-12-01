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

package comments

import (
	"time"

	"piko.sh/piko"
	"piko.sh/piko/wdk/db"

	"testmodule/db/generated"
)

// CreateAction handles adding a new comment to a blog post.
//
// The struct name determines how the action is called from the template:
//
//	action.comments.Create($form)
//	       ---+---  --+--
//	       package   struct name minus "Action" suffix
type CreateAction struct {
	piko.ActionMetadata
}

// CreateInput defines the data the action expects to receive.
//
// The json tags map HTML form field names to struct fields. When the form is submitted,
// Piko deserialises the form data using these tags.
type CreateInput struct {
	PostID     int32  `json:"post_id" validate:"required"`
	AuthorName string `json:"author_name" validate:"required,min=1,max=255"`
	Body       string `json:"body" validate:"required,min=1"`
}

// CreateResponse is returned after a successful creation. It is intentionally empty
// because the client reloads the page to reflect the change.
type CreateResponse struct{}

// Call inserts a new comment for the specified post.
func (a CreateAction) Call(input CreateInput) (CreateResponse, error) {
	conn, err := db.GetDatabaseConnection("blog")
	if err != nil {
		return CreateResponse{}, err
	}

	queries := generated.New(conn)
	if err := queries.CreateComment(a.Ctx(), generated.CreateCommentParams{
		PostID:     input.PostID,
		AuthorName: input.AuthorName,
		Body:       input.Body,
		CreatedAt:  time.Now().Unix(),
	}); err != nil {
		return CreateResponse{}, err
	}

	return CreateResponse{}, nil
}
