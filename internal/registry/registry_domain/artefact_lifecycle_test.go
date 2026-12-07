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

package registry_domain_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
)

const (
	lifecycleArtefactID    = "assets/logo.svg"
	lifecycleBackendID     = "local_disk_cache"
	lifecycleNestedTimeout = 5 * time.Second
)

func TestRegistryService_SubscriberWritingTheSameArtefactDoesNotDeadlock(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		write func(ctx context.Context, service registry_domain.RegistryService) error
		name  string
	}{
		{
			name: "UpsertArtefact",
			write: func(ctx context.Context, service registry_domain.RegistryService) error {
				_, err := service.UpsertArtefact(ctx, lifecycleArtefactID, "logo.svg",
					strings.NewReader("<svg/>"), lifecycleBackendID, nil)
				return err
			},
		},
		{
			name: "AddVariant",
			write: func(ctx context.Context, service registry_domain.RegistryService) error {
				_, err := service.AddVariant(ctx, lifecycleArtefactID, &registry_dto.Variant{
					VariantID:        "minified",
					StorageKey:       "generated/logo.min.svg",
					StorageBackendID: lifecycleBackendID,
					MimeType:         "image/svg+xml",
					ContentHash:      "minified-hash",
					SizeBytes:        6,
				})
				return err
			},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			f := setupTest()
			wireNewArtefactUpsertMocks(&f)
			f.metaStore.GetArtefactFunc = func(_ context.Context, _ string) (*registry_dto.ArtefactMeta, error) {
				return &registry_dto.ArtefactMeta{ID: lifecycleArtefactID}, nil
			}

			var nested atomic.Bool
			var nestedErr error
			f.eventBus.PublishFunc = func(ctx context.Context, _ string, _ orchestrator_domain.Event) error {
				if nested.Swap(true) {
					return nil
				}
				nestedCtx, cancel := context.WithTimeout(ctx, lifecycleNestedTimeout)
				defer cancel()
				_, nestedErr = f.service.UpsertArtefact(nestedCtx, lifecycleArtefactID, "logo.svg", nil,
					lifecycleBackendID, []registry_dto.NamedProfile{{Name: "minified", Profile: registry_dto.DesiredProfile{}}})
				return nil
			}

			require.NoError(t, testCase.write(t.Context(), f.service))

			require.NoError(t, nestedErr, "a subscriber must be able to write the artefact whose event it received")
			assert.Equal(t, int64(2), f.eventBus.PublishCallCount.Load())
		})
	}
}

func TestRegistryService_UpsertArtefact_CancelledWhileWaitingForTheLock(t *testing.T) {
	t.Parallel()

	f := setupTest()
	wireNewArtefactUpsertMocks(&f)
	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	f.metaStore.AtomicUpdateFunc = func(_ context.Context, _ []registry_dto.AtomicAction) error {
		enterOnce.Do(func() {
			close(entered)
			<-release
		})
		return nil
	}

	firstDone := make(chan error, 1)
	go func() {
		_, err := f.service.UpsertArtefact(context.Background(), lifecycleArtefactID, "logo.svg",
			strings.NewReader("<svg/>"), lifecycleBackendID, nil)
		firstDone <- err
	}()
	<-entered

	cause := errors.New("request abandoned")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(cause)

	artefact, err := f.service.UpsertArtefact(ctx, lifecycleArtefactID, "logo.svg", nil, lifecycleBackendID,
		[]registry_dto.NamedProfile{{Name: "minified", Profile: registry_dto.DesiredProfile{}}})

	require.Error(t, err)
	assert.ErrorIs(t, err, cause, "a writer waiting for the lock gives up when its context ends")
	assert.Nil(t, artefact)

	close(release)
	require.NoError(t, <-firstDone)
}
