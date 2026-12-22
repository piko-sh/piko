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
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/crypto/crypto_domain"
	"piko.sh/piko/internal/storage/storage_domain"
)

type stubEncryptionProvider struct {
	crypto_domain.EncryptionProvider
}

func TestSelectCryptoProvider(t *testing.T) {
	t.Parallel()

	awsProvider := &stubEncryptionProvider{}
	firstProvider := &stubEncryptionProvider{}
	secondProvider := &stubEncryptionProvider{}

	testCases := []struct {
		wantProvider     crypto_domain.EncryptionProvider
		name             string
		defaultProvider  string
		wantName         string
		wantActiveKeyID  string
		wantErrSubstring string
		providerNames    []string
		providers        []crypto_domain.EncryptionProvider
		securityConfig   config.SecurityConfig
		wantErr          bool
	}{
		{
			name:            "custom provider uses its own configured key when no active key is set",
			providerNames:   []string{"aws"},
			providers:       []crypto_domain.EncryptionProvider{awsProvider},
			defaultProvider: "aws",
			wantName:        "aws",
			wantProvider:    awsProvider,
			wantActiveKeyID: "",
		},
		{
			name:            "custom provider uses the configured active key",
			providerNames:   []string{"aws"},
			providers:       []crypto_domain.EncryptionProvider{awsProvider},
			defaultProvider: "aws",
			securityConfig:  config.SecurityConfig{ActiveKeyID: new("alias/app-key-2")},
			wantName:        "aws",
			wantProvider:    awsProvider,
			wantActiveKeyID: "alias/app-key-2",
		},
		{
			name:             "custom provider with missing default",
			providerNames:    []string{"aws"},
			providers:        []crypto_domain.EncryptionProvider{awsProvider},
			defaultProvider:  "missing",
			wantErr:          true,
			wantErrSubstring: "not registered",
		},
		{
			name:            "custom providers with no default pick the first registered",
			providerNames:   []string{"first", "second"},
			providers:       []crypto_domain.EncryptionProvider{firstProvider, secondProvider},
			wantName:        "first",
			wantProvider:    firstProvider,
			wantActiveKeyID: "",
		},
		{
			name:            "no custom providers with empty key returns disabled",
			securityConfig:  config.SecurityConfig{EncryptionKey: new("")},
			wantName:        "disabled",
			wantActiveKeyID: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()

			for index, name := range tc.providerNames {
				c.AddCryptoProvider(name, tc.providers[index])
			}
			c.cryptoDefaultProvider = tc.defaultProvider

			gotName, gotProvider, gotKeyID, err := c.selectCryptoProvider(context.Background(), &tc.securityConfig)

			if tc.wantErr {
				require.Error(t, err)
				if tc.wantErrSubstring != "" {
					assert.Contains(t, err.Error(), tc.wantErrSubstring)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantName, gotName)
			assert.Equal(t, tc.wantActiveKeyID, gotKeyID)
			if tc.wantProvider != nil {
				assert.Same(t, tc.wantProvider, gotProvider)
			}
		})
	}
}

func TestCreateProviderFromConfig(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name             string
		wantName         string
		wantErrSubstring string
		securityConfig   config.SecurityConfig
		wantErr          bool
	}{
		{
			name:           "nil provider type defaults to local_aes_gcm and returns disabled with no key",
			securityConfig: config.SecurityConfig{},
			wantName:       "disabled",
		},
		{
			name:           "explicit local_aes_gcm with no key returns disabled",
			securityConfig: config.SecurityConfig{CryptoProvider: new("local_aes_gcm")},
			wantName:       "disabled",
		},
		{
			name:             "aws_kms returns cloud config error",
			securityConfig:   config.SecurityConfig{CryptoProvider: new("aws_kms")},
			wantErr:          true,
			wantErrSubstring: "cannot be configured via config file",
		},
		{
			name:             "gcp_kms returns cloud config error",
			securityConfig:   config.SecurityConfig{CryptoProvider: new("gcp_kms")},
			wantErr:          true,
			wantErrSubstring: "cannot be configured via config file",
		},
		{
			name:             "unknown provider returns error",
			securityConfig:   config.SecurityConfig{CryptoProvider: new("bogus")},
			wantErr:          true,
			wantErrSubstring: "unknown crypto provider",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()

			gotName, _, _, err := c.createProviderFromConfig(context.Background(), &tc.securityConfig)

			if tc.wantErr {
				require.Error(t, err)
				if tc.wantErrSubstring != "" {
					assert.Contains(t, err.Error(), tc.wantErrSubstring)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantName, gotName)
		})
	}
}

func TestCreateLocalAESGCMProvider(t *testing.T) {
	t.Parallel()

	validKey := base64.StdEncoding.EncodeToString([]byte("01234567890123456789012345678901"))

	testCases := []struct {
		name             string
		encryptionKey    string
		wantName         string
		wantActiveKeyID  string
		wantErrSubstring string
		wantNilProvider  bool
		wantErr          bool
	}{
		{
			name:            "empty key returns disabled",
			encryptionKey:   "",
			wantName:        "disabled",
			wantNilProvider: true,
		},
		{
			name:            "valid base64 key creates provider",
			encryptionKey:   validKey,
			wantName:        "local_aes_gcm",
			wantActiveKeyID: "piko-default-key",
		},
		{
			name:             "invalid key returns error",
			encryptionKey:    "not-valid-base64-!!!",
			wantErr:          true,
			wantErrSubstring: "failed to create local encryption provider",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &Container{}
			securityConfig := &config.SecurityConfig{EncryptionKey: new(tc.encryptionKey)}

			gotName, gotProvider, gotKeyID, err := c.createLocalAESGCMProvider(securityConfig)

			if tc.wantErr {
				require.Error(t, err)
				if tc.wantErrSubstring != "" {
					assert.Contains(t, err.Error(), tc.wantErrSubstring)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantName, gotName)

			if tc.wantNilProvider {
				assert.Nil(t, gotProvider)
			} else {
				assert.NotNil(t, gotProvider)
				assert.Equal(t, tc.wantActiveKeyID, gotKeyID)
			}
		})
	}
}

func TestGetCryptoService_RoundTripsWithAConfiguredKey(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.serverConfig.Security.EncryptionKey = new(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	c.serverConfig.Security.DataKeyCacheTTL = new(time.Minute)
	c.serverConfig.Security.DataKeyCacheMaxSize = new(16)

	service, err := c.GetCryptoService()
	require.NoError(t, err)

	ciphertext, err := service.Encrypt(context.Background(), "secret")
	require.NoError(t, err)
	assert.NotEqual(t, "secret", ciphertext)
	plaintext, err := service.Decrypt(context.Background(), ciphertext)
	require.NoError(t, err)
	assert.Equal(t, "secret", plaintext)
}

func TestGetCryptoService_IsDisabledWithoutAKey(t *testing.T) {
	t.Parallel()

	service, err := NewContainer().GetCryptoService()

	require.NoError(t, err)
	assert.IsType(t, &crypto_domain.DisabledCryptoService{}, service)
}

func TestGetCryptoService_ReportsAnInvalidKey(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.serverConfig.Security.EncryptionKey = new("not base64!")

	service, err := c.GetCryptoService()

	require.Error(t, err)
	assert.Nil(t, service)
}

func TestRegisterStorageCryptoTransformer_SkipsWhenCryptoDisabled(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	storageService := storage_domain.NewService(t.Context())
	t.Cleanup(func() { _ = storageService.Close(context.Background()) })

	c.registerStorageCryptoTransformer(storageService)

	assert.False(t, storageService.HasTransformer("crypto-service"),
		"a disabled crypto service must not be registered as a storage transformer")
}

func TestRegisterStorageCryptoTransformer_SkipsWhenCryptoFailed(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.cryptoOnce.Do(func() { c.cryptoErr = errors.New("key provider unreachable") })
	storageService := storage_domain.NewService(t.Context())
	t.Cleanup(func() { _ = storageService.Close(context.Background()) })

	c.registerStorageCryptoTransformer(storageService)

	assert.False(t, storageService.HasTransformer("crypto-service"),
		"a crypto service that failed to start must not be registered as a storage transformer")
}

func TestRegisterStorageCryptoTransformer_RegistersWhenCryptoConfigured(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.serverConfig.Security.EncryptionKey = new(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	storageService := storage_domain.NewService(t.Context())
	t.Cleanup(func() { _ = storageService.Close(context.Background()) })

	c.registerStorageCryptoTransformer(storageService)

	assert.True(t, storageService.HasTransformer("crypto-service"))
}

func TestGetCryptoService(t *testing.T) {
	t.Parallel()

	validKey := base64.StdEncoding.EncodeToString([]byte("01234567890123456789012345678901"))

	testCases := []struct {
		name             string
		encryptionKey    string
		providerType     string
		wantErrSubstring string
		wantEnabled      bool
	}{
		{name: "no key leaves encryption disabled"},
		{name: "local key encrypts and decrypts", encryptionKey: validKey, wantEnabled: true},
		{name: "cloud provider needs options", providerType: "aws_kms", wantErrSubstring: "crypto_provider_aws_kms"},
		{name: "bad key", encryptionKey: "not base64!", wantErrSubstring: "failed to create local encryption provider"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			c := NewContainer()
			if testCase.encryptionKey != "" {
				c.serverConfig.Security.EncryptionKey = new(testCase.encryptionKey)
			}
			if testCase.providerType != "" {
				c.serverConfig.Security.CryptoProvider = new(testCase.providerType)
			}
			c.serverConfig.Security.DataKeyCacheTTL = new(time.Minute)
			c.serverConfig.Security.DataKeyCacheMaxSize = new(16)
			c.cacheOnce.Do(func() {})
			c.cacheErr = errors.New("cache unavailable")

			service, err := c.GetCryptoService()

			if testCase.wantErrSubstring != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErrSubstring)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, service)
			if !testCase.wantEnabled {
				_, encryptErr := service.Encrypt(t.Context(), "secret")
				assert.Error(t, encryptErr)
				return
			}
			ciphertext, err := service.Encrypt(t.Context(), "secret")
			require.NoError(t, err)
			assert.NotEqual(t, "secret", ciphertext)
			plaintext, err := service.Decrypt(t.Context(), ciphertext)
			require.NoError(t, err)
			assert.Equal(t, "secret", plaintext)
			activeKey, err := service.GetActiveKeyID(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "piko-default-key", activeKey)
		})
	}
}

func TestSetCryptoService_ReplacesTheService(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	replacement := crypto_domain.NewDisabledCryptoService()

	c.SetCryptoService(replacement)

	assert.Same(t, replacement, c.cryptoService)
}
