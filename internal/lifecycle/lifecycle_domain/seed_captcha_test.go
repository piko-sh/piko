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

package lifecycle_domain

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/captcha/captcha_domain"
	"piko.sh/piko/internal/captcha/captcha_dto"
	"piko.sh/piko/internal/provider/provider_domain"
)

type fakeCaptchaProvider struct {
	captcha_domain.CaptchaProvider
	requirements *captcha_dto.RenderRequirements
}

func (p fakeCaptchaProvider) RenderRequirements() *captcha_dto.RenderRequirements {
	return p.requirements
}

type fakeCaptchaService struct {
	captcha_domain.CaptchaServicePort
	providers map[string]captcha_domain.CaptchaProvider
}

func (*fakeCaptchaService) IsEnabled() bool { return true }

func (s *fakeCaptchaService) ListProviders(context.Context) []provider_domain.ProviderInfo {
	infos := make([]provider_domain.ProviderInfo, 0, len(s.providers))
	for name := range s.providers {
		infos = append(infos, provider_domain.ProviderInfo{Name: name})
	}
	return infos
}

func (s *fakeCaptchaService) GetProviderByName(_ context.Context, name string) (captcha_domain.CaptchaProvider, error) {
	provider, ok := s.providers[name]
	if !ok {
		return nil, errSeedTest
	}
	return provider, nil
}

func initScript(content string, err error) func() (string, error) {
	return func() (string, error) { return content, err }
}

func TestSeedCaptcha(t *testing.T) {
	t.Parallel()

	service := &fakeCaptchaService{providers: map[string]captcha_domain.CaptchaProvider{
		"client":      fakeCaptchaProvider{requirements: &captcha_dto.RenderRequirements{InitScript: initScript("init();", nil)}},
		"server":      fakeCaptchaProvider{requirements: &captcha_dto.RenderRequirements{ServerSideToken: true, InitScript: initScript("x", nil)}},
		"no-script":   fakeCaptchaProvider{requirements: &captcha_dto.RenderRequirements{}},
		"broken":      fakeCaptchaProvider{requirements: &captcha_dto.RenderRequirements{InitScript: initScript("", errSeedTest)}},
		"no-required": fakeCaptchaProvider{},
	}}
	seeder := NewAssetSeeder(AssetSeederDependencies{CaptchaService: service, FileSystem: NewMockFileSystem()})

	t.Run("seeds only client-side init scripts", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		require.NoError(t, seeder.seedCaptcha(t.Context(), SeedPlan{Captcha: true}, sink))
		assert.Equal(t, map[string]string{"captcha/init-client.js": "init();"}, sink.content)
	})

	t.Run("skipped when the plan omits it", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		require.NoError(t, seeder.seedCaptcha(t.Context(), SeedPlan{}, sink))
		assert.Empty(t, sink.content)
	})

	t.Run("fails when the sink refuses a script", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		sink.upsertErr = errSeedTest
		require.ErrorIs(t, seeder.seedCaptcha(t.Context(), SeedPlan{Captcha: true}, sink), errSeedTest)
	})

	t.Run("skipped without a captcha service", func(t *testing.T) {
		t.Parallel()
		sink := newRecordingSeedSink()
		bare := NewAssetSeeder(AssetSeederDependencies{FileSystem: NewMockFileSystem()})
		require.NoError(t, bare.seedCaptcha(t.Context(), SeedPlan{Captcha: true}, sink))
		assert.Empty(t, sink.content)
	})
}
