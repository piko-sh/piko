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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/wdk/clock"
)

type blobGCHoldChecker interface {
	BlobGCHeld(ctx context.Context) (bool, error)
}

type holdingMetadataStore struct {
	err       error
	heldSince time.Time
	registry_domain.MockMetadataStore
	found bool
}

func (s *holdingMetadataStore) LatestBlobGCHold(context.Context) (time.Time, bool, error) {
	return s.heldSince, s.found, s.err
}

func newHoldChecker(t *testing.T, store registry_domain.MetadataStore, now time.Time, options ...registry_domain.RegistryServiceOption) blobGCHoldChecker {
	t.Helper()
	options = append(options, registry_domain.WithRegistryClock(clock.NewMockClock(now)))
	service := registry_domain.NewRegistryService(store, nil, &registry_domain.MockEventBus{}, nil, options...)
	checker, ok := service.(blobGCHoldChecker)
	require.True(t, ok, "the registry service reports blob GC holds")
	return checker
}

func TestBlobGCHeld(t *testing.T) {
	t.Parallel()

	heldSince := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	testCases := []struct {
		now     time.Time
		store   registry_domain.MetadataStore
		name    string
		options []registry_domain.RegistryServiceOption
		want    bool
		wantErr bool
	}{
		{name: "store without hold support", store: &registry_domain.MockMetadataStore{}, now: heldSince},
		{name: "no hold recorded", store: &holdingMetadataStore{}, now: heldSince},
		{name: "hold within the default grace", store: &holdingMetadataStore{heldSince: heldSince, found: true}, now: heldSince.Add(time.Hour), want: true},
		{name: "hold past the default grace", store: &holdingMetadataStore{heldSince: heldSince, found: true}, now: heldSince.Add(registry_domain.DefaultBlobGCHoldGrace)},
		{
			name:    "custom grace",
			store:   &holdingMetadataStore{heldSince: heldSince, found: true},
			now:     heldSince.Add(2 * time.Hour),
			options: []registry_domain.RegistryServiceOption{registry_domain.WithBlobGCHoldGrace(time.Hour)},
		},
		{name: "unreadable hold counts as held", store: &holdingMetadataStore{err: errors.New("db down")}, now: heldSince, want: true, wantErr: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			held, err := newHoldChecker(t, testCase.store, testCase.now, testCase.options...).BlobGCHeld(t.Context())
			if testCase.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, testCase.want, held)
		})
	}
}

func TestWithBlobGCHoldGrace_IgnoresNonPositiveValues(t *testing.T) {
	t.Parallel()

	heldSince := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	store := &holdingMetadataStore{heldSince: heldSince, found: true}

	held, err := newHoldChecker(t, store, heldSince.Add(time.Hour), registry_domain.WithBlobGCHoldGrace(0)).BlobGCHeld(t.Context())

	require.NoError(t, err)
	assert.True(t, held)
}

func TestWithRegistryClock_IgnoresNil(t *testing.T) {
	t.Parallel()

	service := registry_domain.NewRegistryService(&holdingMetadataStore{}, nil, &registry_domain.MockEventBus{}, nil, registry_domain.WithRegistryClock(nil))
	checker, ok := service.(blobGCHoldChecker)
	require.True(t, ok)

	held, err := checker.BlobGCHeld(t.Context())

	require.NoError(t, err)
	assert.False(t, held)
}
