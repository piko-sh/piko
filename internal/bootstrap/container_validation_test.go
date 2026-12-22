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

package bootstrap

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cache_provider_mock "piko.sh/piko/internal/cache/cache_adapters/provider_mock"
	"piko.sh/piko/internal/cache/cache_domain"
	"piko.sh/piko/internal/crypto/crypto_domain"
	email_mock "piko.sh/piko/internal/email/email_adapters/provider_mock"
	"piko.sh/piko/internal/image/image_domain"
	"piko.sh/piko/internal/llm/llm_domain"
	"piko.sh/piko/internal/midend/midend_dto"
	"piko.sh/piko/internal/notification/notification_domain"
	storage_mock "piko.sh/piko/internal/storage/storage_adapters/provider_mock"
	"piko.sh/piko/internal/video/video_domain"
)

func TestValidateProviderConfiguration_NoProvidersNoDefaults(t *testing.T) {
	t.Parallel()
	c := NewContainer()

	err := c.ValidateProviderConfiguration()
	assert.NoError(t, err, "expected no error with empty configuration")
}

func TestValidateProviderConfiguration_EmailDefaultWithoutProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetEmailDefaultProvider("missing-provider")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default provider is not registered")
	assert.Contains(t, err.Error(), "email default provider", "error should mention email provider")
	assert.Contains(t, err.Error(), "missing-provider", "error should mention the missing provider name")
}

func TestValidateProviderConfiguration_EmailDefaultWithProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.AddEmailProvider("my-email", email_mock.NewMockEmailProvider())
	c.SetEmailDefaultProvider("my-email")

	err := c.ValidateProviderConfiguration()
	assert.NoError(t, err, "expected no error when default matches registered provider")
}

func TestValidateProviderConfiguration_EmailProvidersWithoutDefault(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name      string
		providers []string
		wantError bool
	}{
		{name: "single provider needs no default", providers: []string{"outbox"}, wantError: false},
		{name: "provider named default wins", providers: []string{"default", "archive"}, wantError: false},
		{name: "several providers need a default", providers: []string{"outbox", "archive"}, wantError: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			for _, name := range testCase.providers {
				c.AddEmailProvider(name, email_mock.NewMockEmailProvider())
			}

			err := c.ValidateProviderConfiguration()
			if !testCase.wantError {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), errEmailDefaultProviderRequired.Error())
			assert.Contains(t, err.Error(), "archive, outbox")
		})
	}
}

func TestValidateProviderConfiguration_EmailProvidersWithServiceOverride(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.AddEmailProvider("outbox", email_mock.NewMockEmailProvider())
	c.AddEmailProvider("archive", email_mock.NewMockEmailProvider())
	c.emailServiceOverride = &stubEmailService{}

	require.NoError(t, c.ValidateProviderConfiguration())
}

func TestValidateProviderConfiguration_StorageDefaultWithoutProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetStorageDefaultProvider("missing-storage")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default provider is not registered")
	assert.Contains(t, err.Error(), "storage default provider", "error should mention storage provider")
}

func TestValidateProviderConfiguration_StorageDefaultWithProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.AddStorageProvider("my-storage", storage_mock.NewMockStorageProvider())
	c.SetStorageDefaultProvider("my-storage")

	err := c.ValidateProviderConfiguration()
	assert.NoError(t, err, "expected no error when default matches registered provider")
}

func TestValidateProviderConfiguration_CacheDefaultWithoutProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetCacheDefaultProvider("missing-cache")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default provider is not registered")
	assert.Contains(t, err.Error(), "cache default provider", "error should mention cache provider")
}

func TestValidateProviderConfiguration_CryptoDefaultWithoutProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetCryptoDefaultProvider("missing-crypto")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default provider is not registered")
	assert.Contains(t, err.Error(), "crypto default provider", "error should mention crypto provider")
}

func TestValidateProviderConfiguration_NotificationDefaultWithoutProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetNotificationDefaultProvider("missing-notification")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default provider is not registered")
	assert.Contains(t, err.Error(), "notification default provider", "error should mention notification provider")
}

func TestValidateProviderConfiguration_MultipleErrors(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.SetEmailDefaultProvider("missing-email")
	c.SetStorageDefaultProvider("missing-storage")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when multiple defaults are missing")
	assert.Contains(t, err.Error(), "email default provider", "error should mention email provider")
	assert.Contains(t, err.Error(), "storage default provider", "error should mention storage provider")
}

func TestValidateProviderConfiguration_DefaultPointsToWrongProvider(t *testing.T) {
	t.Parallel()
	c := NewContainer()
	c.AddEmailProvider("provider-a", email_mock.NewMockEmailProvider())
	c.SetEmailDefaultProvider("provider-b")

	err := c.ValidateProviderConfiguration()
	require.Error(t, err, "expected error when default points to unregistered provider")
	assert.Contains(t, err.Error(), "provider-b", "error should mention the missing provider name")
	assert.Contains(t, err.Error(), "provider-a", "error should list available providers")
}

func TestValidateProviderConfiguration_NamedCacheProviders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		registered      string
		rateLimiterName string
		llmName         string
		wantErr         string
	}{
		{name: "no names set"},
		{name: "built-in otter without registered providers", rateLimiterName: "otter", llmName: "otter"},
		{name: "registered provider", registered: "redis", rateLimiterName: "redis", llmName: "redis"},
		{name: "rate limiter provider without registered providers", rateLimiterName: "redis", wantErr: `rate limiter cache provider "redis" specified but no cache providers registered`},
		{name: "unregistered LLM provider", registered: "redis", llmName: "valkey", wantErr: `LLM cache provider "valkey" not found in registered cache providers: redis`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			container := NewContainer()
			if testCase.registered != "" {
				container.cacheProviders = map[string]cache_domain.Provider{testCase.registered: cache_provider_mock.NewMockProvider()}
			}
			container.SetRateLimiterCacheProvider(testCase.rateLimiterName)
			container.SetLLMCacheProvider(testCase.llmName)

			err := container.ValidateProviderConfiguration()

			if testCase.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, testCase.wantErr)
		})
	}
}

func TestValidateProviderConfiguration_NamedCacheProvidersOnSuppliedService(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name            string
		rateLimiterName string
		llmName         string
		wantErr         string
	}{
		{name: "provider registered on the supplied service", rateLimiterName: "redis", llmName: "redis"},
		{name: "provider missing from the supplied service", llmName: "valkey", wantErr: `LLM cache provider "valkey" not found in registered cache providers: redis`},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			service := cache_domain.NewService("redis")
			require.NoError(t, service.RegisterProvider(t.Context(), "redis", cache_provider_mock.NewMockProvider()))
			t.Cleanup(func() { _ = service.Close(context.Background()) })

			container := NewContainer()
			container.SetCacheService(service)
			container.SetRateLimiterCacheProvider(testCase.rateLimiterName)
			container.SetLLMCacheProvider(testCase.llmName)

			err := container.ValidateProviderConfiguration()

			if testCase.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, testCase.wantErr)
		})
	}
}

func TestValidateProviderConfiguration_MediaAndLLMDefaultsWithoutProviders(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		configure func(c *Container)
		name      string
		wantText  string
	}{
		{
			name:      "image transformer",
			configure: func(c *Container) { c.defaultImageTransformer = "imgproxy" },
			wantText:  "image default transformer",
		},
		{
			name:      "video transcoder",
			configure: func(c *Container) { c.defaultVideoTranscoder = "ffmpeg" },
			wantText:  "video default transcoder",
		},
		{
			name:      "llm provider",
			configure: func(c *Container) { c.llmDefaultProvider = "openai" },
			wantText:  "llm default provider",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			testCase.configure(c)

			err := c.ValidateProviderConfiguration()

			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantText)
			assert.Contains(t, err.Error(), "specified but no")
		})
	}
}

func TestValidateProviderConfiguration_PMLBreakpoint(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name       string
		breakpoint string
		wantErr    bool
	}{
		{name: "unset keeps the default", breakpoint: "", wantErr: false},
		{name: "a pixel length is accepted", breakpoint: "600px", wantErr: false},
		{name: "a decimal em length is accepted", breakpoint: "37.5em", wantErr: false},
		{name: "a missing unit is rejected", breakpoint: "600", wantErr: true},
		{name: "a negative length is rejected", breakpoint: "-600px", wantErr: true},
		{name: "css injection is rejected", breakpoint: "600px){body{display:none}", wantErr: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			c := NewContainer()
			c.SetPMLBreakpoint(testCase.breakpoint)

			err := c.ValidateProviderConfiguration()

			if testCase.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "PML breakpoint")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestValidateProviderConfiguration_OptimisationKindsNotDuplicated(t *testing.T) {
	t.Parallel()

	t.Run("sentinel error alone appears once", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.optimisationKinds = map[midend_dto.PassID]midend_dto.ComponentKinds{
			midend_dto.PassID("bogus_pass"): midend_dto.AllKinds,
		}

		err := c.ValidateProviderConfiguration()
		require.Error(t, err)
		require.ErrorIs(t, err, ErrUnsupportedOptimisationKindsPass)
		assert.Equal(t, 1, strings.Count(err.Error(), "bogus_pass"), "error text must not repeat the optimisation failure: %s", err.Error())
	})

	t.Run("sentinel error alongside provider error appears once", func(t *testing.T) {
		t.Parallel()

		c := NewContainer()
		c.SetEmailDefaultProvider("missing-email")
		c.optimisationKinds = map[midend_dto.PassID]midend_dto.ComponentKinds{
			midend_dto.PassID("bogus_pass"): midend_dto.AllKinds,
		}

		err := c.ValidateProviderConfiguration()
		require.Error(t, err)
		require.ErrorIs(t, err, ErrUnsupportedOptimisationKindsPass)
		assert.Contains(t, err.Error(), "missing-email")
		assert.Equal(t, 1, strings.Count(err.Error(), "bogus_pass"), "error text must not repeat the optimisation failure: %s", err.Error())
	})
}

func TestValidateProviderConfiguration_EachProviderKind(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		configure   func(c *Container, registered bool)
		name        string
		wantMissing string
		wantUnknown string
	}{
		{
			name: "cache",
			configure: func(c *Container, registered bool) {
				c.cacheDefaultProvider = "main"
				if registered {
					c.cacheProviders = map[string]cache_domain.Provider{"other": nil}
				}
			},
			wantMissing: `cache default provider "main" specified but no providers registered`,
			wantUnknown: `cache default provider "main" not found in registered providers: other`,
		},
		{
			name: "crypto",
			configure: func(c *Container, registered bool) {
				c.cryptoDefaultProvider = "main"
				if registered {
					c.cryptoProviders = map[string]crypto_domain.EncryptionProvider{"other": nil}
				}
			},
			wantMissing: `crypto default provider "main" specified but no providers registered`,
			wantUnknown: `crypto default provider "main" not found in registered providers: other`,
		},
		{
			name: "notification",
			configure: func(c *Container, registered bool) {
				c.notificationDefaultProvider = "main"
				if registered {
					c.notificationProviders = map[string]notification_domain.NotificationProviderPort{"other": nil}
				}
			},
			wantMissing: `notification default provider "main" specified but no providers registered`,
			wantUnknown: `notification default provider "main" not found in registered providers: other`,
		},
		{
			name: "image",
			configure: func(c *Container, registered bool) {
				c.defaultImageTransformer = "main"
				if registered {
					c.imageTransformers = map[string]image_domain.TransformerPort{"other": nil}
				}
			},
			wantMissing: `image default transformer "main" specified but no transformers registered`,
			wantUnknown: `image default transformer "main" not found in registered transformers: other`,
		},
		{
			name: "video",
			configure: func(c *Container, registered bool) {
				c.defaultVideoTranscoder = "main"
				if registered {
					c.videoTranscoders = map[string]video_domain.TranscoderPort{"other": nil}
				}
			},
			wantMissing: `video default transcoder "main" specified but no transcoders registered`,
			wantUnknown: `video default transcoder "main" not found in registered transcoders: other`,
		},
		{
			name: "llm",
			configure: func(c *Container, registered bool) {
				c.llmDefaultProvider = "main"
				if registered {
					c.llmProviders = map[string]llm_domain.LLMProviderPort{"other": nil}
				}
			},
			wantMissing: `llm default provider "main" specified but no providers registered`,
			wantUnknown: `llm default provider "main" not found in registered providers: other`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			missing := NewContainer()
			tc.configure(missing, false)
			require.ErrorContains(t, missing.ValidateProviderConfiguration(), tc.wantMissing)

			unknown := NewContainer()
			tc.configure(unknown, true)
			require.ErrorContains(t, unknown.ValidateProviderConfiguration(), tc.wantUnknown)
		})
	}
}

func TestProviderNames_EmptyMap(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "(none)", providerNames(map[string]int{}))
}
