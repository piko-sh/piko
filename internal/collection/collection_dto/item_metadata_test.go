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

package collection_dto

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type metadataTarget struct {
	Title string `json:"title"`
	Order int    `json:"order"`
}

func TestMetadataMapInto(t *testing.T) {
	t.Parallel()

	var target metadataTarget
	require.NoError(t, MetadataMap{"title": "Guide", "ORDER": int64(2)}.Into(reflect.ValueOf(&target).Elem()))
	assert.Equal(t, metadataTarget{Title: "Guide", Order: 2}, target)

	kept := metadataTarget{Title: "kept"}
	require.NoError(t, MetadataMap(nil).Into(reflect.ValueOf(&kept).Elem()))
	assert.Equal(t, "kept", kept.Title)

	require.Error(t, MetadataMap{"order": "many"}.Into(reflect.ValueOf(&target).Elem()))
}

func TestMetadataMapLookupString(t *testing.T) {
	t.Parallel()

	metadata := MetadataMap{"url": "/a", "order": 1}
	url, found := metadata.LookupString("url")
	require.True(t, found)
	assert.Equal(t, "/a", url)
	_, found = metadata.LookupString("order")
	assert.False(t, found)
	_, found = MetadataMap(nil).LookupString("url")
	assert.False(t, found)
}
