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

package email_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/apitest"
	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/wdk/email"
)

func TestEmailFacadeAPI(t *testing.T) {

	surface := apitest.Surface{

		"ProviderPort": (*email.ProviderPort)(nil),

		"SendParams": email.SendParams{},

		"Attachment": email.Attachment{},

		"MultiError": email.MultiError{},

		"DispatcherConfig": email.DispatcherConfig{},

		"DispatcherStats": email.DispatcherStats{},

		"DeadLetterEntry": email.DeadLetterEntry{},

		"EmailNameDefault": email.EmailNameDefault,

		"PremailerOptions": email.PremailerOptions{},

		"DefaultPremailerOptions": email.DefaultPremailerOptions,

		"WithRateLimit": email.WithRateLimit,

		"WithUnlimitedRate": email.WithUnlimitedRate,
	}

	apitest.Check(t, surface, filepath.Join("facade_test.golden.yaml"))
}

func TestDefaultPremailerOptions_KeepsInliningDefaults(t *testing.T) {
	t.Parallel()

	opts := email.DefaultPremailerOptions()

	require.True(t, opts.ExpandShorthands)
	require.True(t, opts.MakeLeftoverImportant)
	require.True(t, opts.KeepBangImportant)
	require.Empty(t, opts.Theme, "an empty theme lets the renderer fall back to the site theme")
}

func TestProviderOptions_ConfigureRateLimit(t *testing.T) {
	t.Parallel()

	defaults := email_domain.ProviderRateLimitConfig{CallsPerSecond: 10, Burst: 5}

	require.NotNil(t, email_domain.ApplyProviderOptions(defaults))
	require.NotNil(t, email_domain.ApplyProviderOptions(defaults, email.WithRateLimit(1, 1)))
	require.Nil(t, email_domain.ApplyProviderOptions(defaults, email.WithUnlimitedRate()),
		"WithUnlimitedRate must turn the limiter off")
}

func TestNewEmailBuilder_NilServiceYieldsPanicSafeBuilder(t *testing.T) {
	t.Parallel()

	builder, err := email.NewEmailBuilder(nil)

	require.Error(t, err)
	require.NotNil(t, builder, "a nil service must still yield a non-nil builder so best-effort callers do not panic")
	require.NotPanics(t, func() {
		require.ErrorIs(t, builder.Do(context.Background()), err)
	})
}

func TestNewTemplatedEmailBuilder_NilServiceYieldsPanicSafeBuilder(t *testing.T) {
	t.Parallel()

	builder, err := email.NewTemplatedEmailBuilder[map[string]any](nil)

	require.Error(t, err)
	require.NotNil(t, builder, "a nil service must still yield a non-nil templated builder")
	require.NotPanics(t, func() {
		require.ErrorIs(t, builder.Do(context.Background()), err)
	})
}
