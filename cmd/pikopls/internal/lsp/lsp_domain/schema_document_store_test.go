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

package lsp_domain

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.lsp.dev/uri"

	"piko.sh/piko/wdk/clock"
)

func TestSchemaDocuments_UpdateSupersedesTheRunningCheck(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	documentURI := uri.File("/project/schemas/order.pwk")

	_, open, err := documents.update(schemaUpdate{uri: documentURI})
	require.NoError(t, err)
	assert.False(t, open, "a closed document without text is not opened")

	first, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte("a"), version: 3})
	require.NoError(t, err)
	require.True(t, open)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	require.True(t, documents.attach(documentURI, first.generation, cancel))

	second, open, err := documents.update(schemaUpdate{uri: documentURI})
	require.NoError(t, err)
	require.True(t, open)
	assert.ErrorIs(t, context.Cause(ctx), errSchemaCheckSuperseded)
	assert.ErrorIs(t, context.Cause(ctx), context.Canceled)
	assert.Equal(t, []byte("a"), second.content, "nil keeps the text")
	assert.Equal(t, int32(3), second.version, "zero keeps the version")
	assert.False(t, documents.isCurrent(documentURI, first.generation))
	assert.True(t, documents.isCurrent(documentURI, second.generation))
	assert.False(t, documents.attach(documentURI, first.generation, cancel), "an old check cannot attach")

	secondCtx, secondCancel := context.WithCancelCause(t.Context())
	defer secondCancel(nil)
	require.True(t, documents.attach(documentURI, second.generation, secondCancel))
	generation, version, removed := documents.remove(documentURI)
	require.True(t, removed)
	assert.Greater(t, generation, second.generation)
	assert.Equal(t, int32(3), version)
	assert.ErrorIs(t, context.Cause(secondCtx), errSchemaDocumentClosed)
	assert.ErrorIs(t, context.Cause(secondCtx), context.Canceled)

	_, _, removed = documents.remove(documentURI)
	assert.False(t, removed)
}

func TestSchemaDocuments_PendingRegenerateClearsOnUnsavedEdit(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	documentURI := uri.File("/project/schemas/order.pwk")

	_, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaTestOrder), version: 1})
	require.NoError(t, err)
	require.True(t, open)

	saveCheck, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaTestOrderWider), regenerate: true})
	require.NoError(t, err)
	require.True(t, open)
	assert.True(t, saveCheck.regenerate)

	revalidateCheck, open, err := documents.update(schemaUpdate{uri: documentURI, revalidate: true})
	require.NoError(t, err)
	require.True(t, open)
	assert.True(t, revalidateCheck.regenerate, "revalidation preserves uncompleted save regeneration")

	editCheck, open, err := documents.update(schemaUpdate{uri: documentURI, content: []byte(schemaTestOrderBroken), version: 2})
	require.NoError(t, err)
	require.True(t, open)
	assert.False(t, editCheck.regenerate, "new unsaved edit clears pending regeneration")
}

func TestSchemaDocuments_DebounceBurstIsBoundedByMaxWait(t *testing.T) {
	t.Parallel()
	mockClock := clock.NewMockClock(time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	documentURI := uri.File("/project/schemas/order.pwk")
	const (
		editDelay = 100 * time.Millisecond
		maxWait   = 250 * time.Millisecond
	)

	first, open, err := documents.update(schemaUpdate{
		uri:     documentURI,
		content: []byte("v1"),
		now:     mockClock.Now(),
		delay:   editDelay,
		maxWait: maxWait,
		version: 1,
	})
	require.NoError(t, err)
	require.True(t, open)
	assert.Equal(t, 100*time.Millisecond, first.delay)

	mockClock.Advance(80 * time.Millisecond)
	second, _, err := documents.update(schemaUpdate{
		uri:     documentURI,
		content: []byte("v2"),
		now:     mockClock.Now(),
		delay:   editDelay,
		maxWait: maxWait,
		version: 2,
	})
	require.NoError(t, err)
	assert.Equal(t, 100*time.Millisecond, second.delay)

	mockClock.Advance(100 * time.Millisecond)
	third, _, err := documents.update(schemaUpdate{
		uri:     documentURI,
		content: []byte("v3"),
		now:     mockClock.Now(),
		delay:   editDelay,
		maxWait: maxWait,
		version: 3,
	})
	require.NoError(t, err)
	assert.Equal(t, 70*time.Millisecond, third.delay)

	mockClock.Advance(80 * time.Millisecond)
	fourth, _, err := documents.update(schemaUpdate{
		uri:     documentURI,
		content: []byte("v4"),
		now:     mockClock.Now(),
		delay:   editDelay,
		maxWait: maxWait,
		version: 4,
	})
	require.NoError(t, err)
	assert.Zero(t, fourth.delay, "continuous typing cannot starve schema checks beyond maxWait")

	documents.finishBurst(documentURI, fourth.generation)
	mockClock.Advance(10 * time.Millisecond)
	nextBurst, _, err := documents.update(schemaUpdate{
		uri:     documentURI,
		content: []byte("v5"),
		now:     mockClock.Now(),
		delay:   editDelay,
		maxWait: maxWait,
		version: 5,
	})
	require.NoError(t, err)
	assert.Equal(t, editDelay, nextBurst.delay, "a new burst starts with the full delay after publishing")
}

func TestSchemaDocuments_EnforcesBufferCapsAndClearsOnTeardown(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{})
	documents.maxDocuments = 2
	documents.maxDocumentBytes = 10
	documents.maxTotalBytes = 15

	firstURI := uri.File("/project/schemas/first.pwk")
	secondURI := uri.File("/project/schemas/second.pwk")
	thirdURI := uri.File("/project/schemas/third.pwk")

	_, open, err := documents.update(schemaUpdate{uri: firstURI, content: make([]byte, 11), version: 1})
	require.ErrorIs(t, err, errSchemaDocumentTooLarge)
	assert.False(t, open)
	assert.Empty(t, documents.openURIs())

	firstCheck, open, err := documents.update(schemaUpdate{uri: firstURI, content: make([]byte, 8), version: 1})
	require.NoError(t, err)
	require.True(t, open)
	firstCtx, firstCancel := context.WithCancelCause(t.Context())
	defer firstCancel(nil)
	require.True(t, documents.attach(firstURI, firstCheck.generation, firstCancel))

	_, open, err = documents.update(schemaUpdate{uri: secondURI, content: make([]byte, 8), version: 1})
	require.ErrorIs(t, err, errSchemaDocumentsMemoryLimit)
	assert.False(t, open)

	_, open, err = documents.update(schemaUpdate{uri: secondURI, content: make([]byte, 7), version: 1})
	require.NoError(t, err)
	require.True(t, open)

	_, open, err = documents.update(schemaUpdate{uri: thirdURI, content: []byte("a"), version: 1})
	require.ErrorIs(t, err, errTooManySchemaDocuments)
	assert.False(t, open)

	_, open, err = documents.update(schemaUpdate{uri: secondURI, content: make([]byte, 11), version: 2})
	require.ErrorIs(t, err, errSchemaDocumentTooLarge)
	assert.False(t, open)
	assert.Equal(t, int64(8), documents.totalBytes)
	_, found := documents.documentContent(secondURI)
	assert.False(t, found, "rejected text must not be served")

	_, open, err = documents.update(schemaUpdate{uri: secondURI, content: nil, revalidate: true})
	require.NoError(t, err)
	assert.False(t, open)

	_, open, err = documents.update(schemaUpdate{uri: secondURI, content: make([]byte, 6), version: 3})
	require.NoError(t, err)
	assert.True(t, open)
	content, found := documents.documentContent(secondURI)
	assert.True(t, found)
	assert.Len(t, content, 6)

	documents.clear()
	assert.ErrorIs(t, context.Cause(firstCtx), errSchemaDocumentClosed)
	assert.Empty(t, documents.openURIs())
	assert.Zero(t, documents.totalBytes)
}

func TestSchemaDocuments_RejectedEditCancelsTheRunningCheck(t *testing.T) {
	t.Parallel()
	documents := newSchemaDocuments(SchemaDocumentLimits{MaxDocumentBytes: 10})
	documentURI := uri.File("/project/schemas/order.pwk")

	check, open, err := documents.update(schemaUpdate{uri: documentURI, content: make([]byte, 8), version: 1})
	require.NoError(t, err)
	require.True(t, open)
	checkCtx, checkCancel := context.WithCancelCause(t.Context())
	defer checkCancel(nil)
	require.True(t, documents.attach(documentURI, check.generation, checkCancel))

	_, _, err = documents.update(schemaUpdate{uri: documentURI, content: make([]byte, 11), version: 2})
	require.ErrorIs(t, err, errSchemaDocumentTooLarge)
	assert.ErrorIs(t, context.Cause(checkCtx), errSchemaCheckSuperseded)
	assert.False(t, documents.isCurrent(documentURI, check.generation))
}
