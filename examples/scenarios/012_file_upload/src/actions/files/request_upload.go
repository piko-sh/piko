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

package files

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"piko.sh/piko"
	"piko.sh/piko/wdk/logger"
	"piko.sh/piko/wdk/storage"
)

var log = logger.GetLogger("files")

// RequestUploadAction generates a presigned PUT URL for client-side S3 upload.
type RequestUploadAction struct {
	piko.ActionMetadata
}

// RequestUploadInput specifies the file to upload.
type RequestUploadInput struct {
	FileName    string `json:"file_name"`
	ContentType string `json:"content_type"`
	FileSize    int64  `json:"file_size"`
}

// RequestUploadOutput contains the presigned URL and temporary key.
type RequestUploadOutput struct {
	UploadURL string `json:"upload_url"`
	TempKey   string `json:"temp_key"`
}

// Call generates a presigned PUT URL for the client to upload directly to S3.
func (a RequestUploadAction) Call(input RequestUploadInput) (RequestUploadOutput, error) {
	ctx := a.Ctx()
	service, err := storage.GetDefaultService()
	if err != nil {
		return RequestUploadOutput{}, fmt.Errorf("getting storage service: %w", err)
	}

	tempKey := fmt.Sprintf("tmp/%s-%s", uuid.New().String(), input.FileName)

	url, err := service.GeneratePresignedUploadURL(ctx, "s3", storage.PresignParams{
		Repository:  "uploads",
		Key:         tempKey,
		ContentType: input.ContentType,
		ExpiresIn:   15 * time.Minute,
	})
	if err != nil {
		return RequestUploadOutput{}, fmt.Errorf("generating presigned URL: %w", err)
	}

	return RequestUploadOutput{
		UploadURL: url,
		TempKey:   tempKey,
	}, nil
}
