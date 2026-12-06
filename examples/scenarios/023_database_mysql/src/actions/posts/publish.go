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

package posts

import (
	"piko.sh/piko"
	"piko.sh/piko/wdk/db"

	"testmodule/db/generated"
)

// PublishAction handles publishing a draft blog post.
//
// The struct name determines how the action is called from the template:
//
//	action.posts.Publish({ id: 1 })
//	       --+--  --+---
//	       package  struct name minus "Action" suffix
type PublishAction struct {
	piko.ActionMetadata
}

// PublishInput defines the data the action expects to receive.
type PublishInput struct {
	ID int32 `json:"id" validate:"required"`
}

// PublishResponse is returned after a successful publish. It is intentionally empty
// because the client reloads the page to reflect the change.
type PublishResponse struct{}

// Call marks the specified post as published.
func (a PublishAction) Call(input PublishInput) (PublishResponse, error) {
	conn, err := db.GetDatabaseConnection("blog")
	if err != nil {
		return PublishResponse{}, err
	}

	queries := generated.New(conn)
	if err := queries.PublishPost(a.Ctx(), input.ID); err != nil {
		return PublishResponse{}, err
	}

	return PublishResponse{}, nil
}
