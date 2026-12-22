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
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/captcha/captcha_adapters/hmac_challenge"
	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/ratelimiter/ratelimiter_dto"
	"piko.sh/piko/internal/security/security_domain"
)

type stubCaptchaProvider struct {
	captcha_domain.CaptchaProvider
}

func TestSelectCaptchaProvider(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantProvider     captcha_domain.CaptchaProvider
		providers        map[string]captcha_domain.CaptchaProvider
		name             string
		defaultProvider  string
		wantName         string
		wantErrSubstring string
		wantErr          bool
	}{
		{
			name:      "single provider selected from options",
			providers: map[string]captcha_domain.CaptchaProvider{"turnstile": &stubCaptchaProvider{}},
			wantName:  "turnstile",
		},
		{
			name:            "default provider from options",
			providers:       map[string]captcha_domain.CaptchaProvider{"turnstile": &stubCaptchaProvider{}, "hcaptcha": &stubCaptchaProvider{}},
			defaultProvider: "hcaptcha",
			wantName:        "hcaptcha",
		},
		{
			name:             "missing default provider returns error",
			providers:        map[string]captcha_domain.CaptchaProvider{"turnstile": &stubCaptchaProvider{}},
			defaultProvider:  "missing",
			wantErr:          true,
			wantErrSubstring: "not registered",
		},
		{
			name:     "disabled when no provider configured",
			wantName: "disabled",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()

			if len(tc.providers) > 0 {
				c.captchaProviders = make(map[string]captcha_domain.CaptchaProvider, len(tc.providers))
				maps.Copy(c.captchaProviders, tc.providers)
			}
			c.captchaDefaultProvider = tc.defaultProvider

			if tc.wantProvider == nil && !tc.wantErr && len(tc.providers) > 0 {
				tc.wantProvider = tc.providers[tc.wantName]
			}

			gotName, gotProvider, err := c.selectCaptchaProvider(context.Background())

			if tc.wantErr {
				require.Error(t, err)
				if tc.wantErrSubstring != "" {
					assert.Contains(t, err.Error(), tc.wantErrSubstring)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantName, gotName)
			if tc.wantProvider != nil {
				assert.Same(t, tc.wantProvider, gotProvider)
			}
		})
	}
}

func TestGetCaptchaService_DisabledWhenNoProviders(t *testing.T) {
	t.Parallel()

	c := NewContainer()

	service, err := c.GetCaptchaService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.IsType(t, &captcha_domain.DisabledCaptchaService{}, service)
}

func TestSetCaptchaService_IsReturnedByTheGetter(t *testing.T) {
	t.Parallel()

	c := NewContainer()

	customService := captcha_domain.NewDisabledCaptchaService()
	c.SetCaptchaService(customService)

	service, err := c.GetCaptchaService()

	require.NoError(t, err)
	assert.Same(t, customService, service)
}

func TestCreateCaptchaProviderFromConfig_HMACChallenge(t *testing.T) {
	t.Parallel()

	c := NewContainer()
	c.serverConfig.Security.CaptchaProvider = new("hmac_challenge")

	gotName, gotProvider, err := c.createCaptchaProviderFromConfig(context.Background())

	require.NoError(t, err)
	assert.Equal(t, "hmac_challenge", gotName)
	assert.NotNil(t, gotProvider)
}

// newHMACCaptchaProvider builds a real HMAC challenge provider for registration tests.
//
// Returns captcha_domain.CaptchaProvider which is ready to register.
func newHMACCaptchaProvider(t *testing.T) captcha_domain.CaptchaProvider {
	t.Helper()

	provider, err := hmac_challenge.NewProvider(hmac_challenge.Config{Secret: []byte("0123456789abcdef0123456789abcdef")})
	require.NoError(t, err)
	return provider
}

func TestGetCaptchaService_RegisteredProviders(t *testing.T) {
	c := newShutdownScopedContainer(t)
	primary := newHMACCaptchaProvider(t)
	secondary := newHMACCaptchaProvider(t)
	c.AddCaptchaProvider("primary", primary)
	c.AddCaptchaProvider("secondary", secondary)
	c.SetCaptchaDefaultProvider("secondary")

	service, err := c.GetCaptchaService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.True(t, service.IsEnabled())
	defaultProvider, err := service.GetDefaultProvider(t.Context())
	require.NoError(t, err)
	assert.Same(t, secondary, defaultProvider)
}

func TestGetCaptchaService_FromConfig(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		rateLimitErr     error
		name             string
		providerType     string
		wantErrSubstring string
		threshold        float64
	}{
		{name: "hmac challenge with rate limiting", providerType: "hmac_challenge", threshold: 0.7},
		{name: "hmac challenge without rate limiting", providerType: "hmac_challenge", rateLimitErr: errors.New("no limiter")},
		{name: "cloud provider needs options", providerType: "turnstile", wantErrSubstring: "captcha_provider_turnstile"},
		{name: "unknown provider", providerType: "mystery", wantErrSubstring: "unknown captcha provider 'mystery'"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			c := NewContainer()
			c.serverConfig.Security.CaptchaProvider = new(testCase.providerType)
			if testCase.threshold > 0 {
				c.serverConfig.Security.CaptchaScoreThreshold = new(testCase.threshold)
			}
			c.rateLimitServiceOnce.Do(func() {})
			c.rateLimitService = &security_domain.MockRateLimitService{}
			c.rateLimitServiceErr = testCase.rateLimitErr

			service, err := c.GetCaptchaService()

			if testCase.wantErrSubstring != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), testCase.wantErrSubstring)
				assert.Nil(t, service)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, service)
			assert.True(t, service.IsEnabled())
		})
	}
}

func TestRateLimitServiceAdapter_IsAllowed(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		checkErr    error
		name        string
		allowed     bool
		wantAllowed bool
	}{
		{name: "allowed", allowed: true, wantAllowed: true},
		{name: "denied", allowed: false, wantAllowed: false},
		{name: "limiter failure", checkErr: errors.New("store down")},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			limiter := &security_domain.MockRateLimitService{
				CheckLimitFunc: func(_ context.Context, key string, limit int, window time.Duration) (ratelimiter_dto.Result, error) {
					assert.Equal(t, "captcha:client", key)
					assert.Equal(t, 5, limit)
					assert.Equal(t, time.Minute, window)
					return ratelimiter_dto.Result{Allowed: testCase.allowed}, testCase.checkErr
				},
			}

			allowed, err := rateLimitServiceAdapter{service: limiter}.IsAllowed(t.Context(), "captcha:client", 5, time.Minute)

			require.ErrorIs(t, err, testCase.checkErr)
			assert.Equal(t, testCase.wantAllowed, allowed)
		})
	}
}

func TestClientIPExtractorFunc_ExtractClientIP(t *testing.T) {
	t.Parallel()

	extractor := clientIPExtractorFunc(func(request *http.Request) string { return request.Header.Get("X-Test-IP") })
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("X-Test-IP", "203.0.113.7")

	assert.Equal(t, "203.0.113.7", extractor.ExtractClientIP(request))
}
