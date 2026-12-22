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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/deadletter/deadletter_adapters"
	email_mock "piko.sh/piko/internal/email/email_adapters/provider_mock"
	"piko.sh/piko/internal/email/email_domain"
	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/templater/templater_domain"
)

func newEmailTestContainer(t *testing.T) *Container {
	t.Helper()
	c := newShutdownScopedContainer(t)
	c.SetEmailTemplateService(&stubEmailTemplateService{})
	c.registryServiceOverride = &registry_domain.MockRegistryService{}
	return c
}

func TestSelectEmailBaseProvider(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		wantProvider     email_domain.EmailProviderPort
		providers        map[string]email_domain.EmailProviderPort
		name             string
		defaultProvider  string
		wantName         string
		wantErrSubstring string
		wantErr          bool
	}{
		{
			name:            "explicit default that exists",
			providers:       map[string]email_domain.EmailProviderPort{"ses": email_mock.NewMockEmailProvider()},
			defaultProvider: "ses",
			wantName:        "ses",
		},
		{
			name:             "explicit default that does not exist",
			providers:        map[string]email_domain.EmailProviderPort{"ses": email_mock.NewMockEmailProvider()},
			defaultProvider:  "sendgrid",
			wantErr:          true,
			wantErrSubstring: "not registered",
		},
		{
			name:      "no explicit default but well-known default key exists",
			providers: map[string]email_domain.EmailProviderPort{email_dto.EmailNameDefault: email_mock.NewMockEmailProvider()},
			wantName:  email_dto.EmailNameDefault,
		},
		{
			name:      "no explicit default and no well-known key picks first",
			providers: map[string]email_domain.EmailProviderPort{"custom": email_mock.NewMockEmailProvider()},
			wantName:  "custom",
		},
		{
			name:     "no providers falls back to stdout",
			wantName: email_dto.EmailNameDefault,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			c.appCtx = context.Background()

			if len(tc.providers) > 0 {
				c.emailProviders = make(map[string]email_domain.EmailProviderPort, len(tc.providers))
				maps.Copy(c.emailProviders, tc.providers)
			}
			c.emailDefaultProvider = tc.defaultProvider

			if tc.wantProvider == nil && !tc.wantErr && len(tc.providers) > 0 {
				tc.wantProvider = tc.providers[tc.wantName]
			}

			gotName, gotProvider, err := c.selectEmailBaseProvider(context.Background())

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
			} else {
				assert.NotNil(t, gotProvider, "fallback provider should not be nil")
			}
		})
	}
}

func TestCreateEmailDispatcher(t *testing.T) {
	t.Parallel()

	baseProvider := email_mock.NewMockEmailProvider()

	testCases := []struct {
		dispatcherConfig *email_dto.DispatcherConfig
		name             string
		hasDispatcher    bool
		wantNil          bool
	}{
		{
			name:          "dispatcher not enabled",
			hasDispatcher: false,
			wantNil:       true,
		},
		{
			name:          "dispatcher enabled with default config",
			hasDispatcher: true,
			wantNil:       false,
		},
		{
			name:          "dispatcher enabled with custom config",
			hasDispatcher: true,
			dispatcherConfig: func() *email_dto.DispatcherConfig {
				return new(email_dto.DefaultDispatcherConfig())
			}(),
			wantNil: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewContainer()
			c.hasEmailDispatcher = tc.hasDispatcher
			c.emailDispatcherConfig = tc.dispatcherConfig

			result := c.createEmailDispatcher(baseProvider)

			if tc.wantNil {
				assert.Nil(t, result)
			} else {
				assert.NotNil(t, result)
			}
		})
	}
}

func TestRegisterEmailProviders_KeepsTheBaseProviderAsTheOnlyProvider(t *testing.T) {
	t.Parallel()

	c := &Container{}
	name, provider, err := c.selectEmailBaseProvider(t.Context())
	require.NoError(t, err)
	service := email_domain.NewServiceWithProviderAndDispatcher(t.Context(), provider, nil, nil, nil)
	require.NoError(t, c.registerEmailProviders(t.Context(), service, name))
	require.Equal(t, []string{"default"}, service.GetProviders(t.Context()))
}

func TestGetEmailService_MakesTheChosenProviderTheDefault(t *testing.T) {
	testCases := []struct {
		name       string
		want       []string
		hasDefault bool
	}{
		{name: "a single named provider", want: []string{"outbox"}},
		{name: "a named default beside a provider called default", want: []string{"default", "outbox"}, hasDefault: true},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			c := newEmailTestContainer(t)
			c.AddEmailProvider("outbox", email_mock.NewMockEmailProvider())
			if testCase.hasDefault {
				c.AddEmailProvider("default", email_mock.NewMockEmailProvider())
				c.SetEmailDefaultProvider("outbox")
			}

			service, err := c.GetEmailService()

			require.NoError(t, err)
			assert.Equal(t, testCase.want, service.GetProviders(t.Context()))
			for _, provider := range service.ListProviders(t.Context()) {
				assert.Equal(t, provider.Name == "outbox", provider.IsDefault)
			}
		})
	}
}

func TestEmailBootstrapRequiresADefaultAmongSeveralProviders(t *testing.T) {
	type templates struct {
		templater_domain.EmailTemplateService
	}
	c := NewContainer()
	c.registryServiceOverride = &registry_domain.MockRegistryService{}
	c.SetEmailTemplateService(templates{})
	c.AddEmailProvider("outbox", email_mock.NewMockEmailProvider())
	c.AddEmailProvider("archive", email_mock.NewMockEmailProvider())

	_, err := c.GetEmailService()

	require.ErrorIs(t, err, errEmailDefaultProviderRequired)
	assert.Contains(t, err.Error(), "archive, outbox")
}

func TestGetEmailService_RequiresTemplateService(t *testing.T) {
	c := newShutdownScopedContainer(t)

	service, err := c.GetEmailService()

	require.ErrorContains(t, err, "email template service is not initialised")
	assert.Nil(t, service)
}

func TestGetEmailService_UsesStdoutProviderByDefault(t *testing.T) {
	c := newEmailTestContainer(t)

	service, err := c.GetEmailService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.NotNil(t, c.GetEmailTemplateService())
	assert.Nil(t, c.GetEmailDispatcher())
}

func TestGetEmailService_RegistersEveryProviderAndDispatcher(t *testing.T) {
	c := newEmailTestContainer(t)
	c.AddEmailProvider("primary", email_mock.NewMockEmailProvider())
	c.AddEmailProvider("secondary", email_mock.NewMockEmailProvider())
	c.SetEmailDefaultProvider("primary")
	c.SetEmailDispatcherConfig(new(email_dto.DefaultDispatcherConfig()))

	service, err := c.GetEmailService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.True(t, service.HasProvider("primary"))
	assert.True(t, service.HasProvider("secondary"))
	require.NotNil(t, c.GetEmailDispatcher())
	assert.NoError(t, service.FlushDispatcher(t.Context()), "the dispatcher is registered with the service")
	assert.ErrorContains(t, c.GetEmailDispatcher().Start(t.Context()), "already running",
		"the dispatcher is started before GetEmailService returns")
}

func TestGetEmailService_FailsForUnknownDefaultProvider(t *testing.T) {
	c := newEmailTestContainer(t)
	c.AddEmailProvider("primary", email_mock.NewMockEmailProvider())
	c.SetEmailDefaultProvider("missing")

	service, err := c.GetEmailService()

	require.ErrorContains(t, err, `email default provider "missing" not registered`)
	assert.Nil(t, service)
}

func TestGetEmailService_FailsWhenRegistryUnavailable(t *testing.T) {
	c := newEmailTestContainer(t)
	registryErr := errors.New("registry unavailable")
	c.registryOnce.Do(func() {})
	c.registryErr = registryErr

	service, err := c.GetEmailService()

	require.ErrorIs(t, err, registryErr)
	assert.Nil(t, service)
}

func TestGetEmailService_FailsForNilAdditionalProvider(t *testing.T) {
	c := newEmailTestContainer(t)
	c.emailProviders = map[string]email_domain.EmailProviderPort{
		"primary": email_mock.NewMockEmailProvider(),
		"broken":  nil,
	}
	c.SetEmailDefaultProvider("primary")

	service, err := c.GetEmailService()

	require.ErrorContains(t, err, "registering additional email providers")
	assert.Nil(t, service)
}

func TestSetEmailDeadLetterAdapter_FeedsDispatcher(t *testing.T) {
	c := newShutdownScopedContainer(t)
	deadLetters := deadletter_adapters.NewMemoryDeadLetterQueue[*email_dto.DeadLetterEntry]()

	c.SetEmailDeadLetterAdapter(deadLetters)
	c.hasEmailDispatcher = true

	assert.Same(t, deadLetters, c.emailDeadLetterAdapter)
	assert.NotNil(t, c.createEmailDispatcher(email_mock.NewMockEmailProvider()))
}

func TestGetEmailService_UsesProviderNamedDefault(t *testing.T) {
	c := newEmailTestContainer(t)
	c.AddEmailProvider(email_dto.EmailNameDefault, email_mock.NewMockEmailProvider())
	c.AddEmailProvider("marketing", email_mock.NewMockEmailProvider())

	service, err := c.GetEmailService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.True(t, service.HasProvider(email_dto.EmailNameDefault))
	assert.True(t, service.HasProvider("marketing"))
}
