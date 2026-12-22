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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/spamdetect/spamdetect_domain"
	"piko.sh/piko/internal/spamdetect/spamdetect_dto"
)

type namedSpamDetector struct {
	spamdetect_domain.Detector
	name string
}

func (d *namedSpamDetector) Name() string { return d.name }

func (*namedSpamDetector) Signals() []spamdetect_dto.Signal { return nil }

func (*namedSpamDetector) Priority() spamdetect_dto.DetectorPriority {
	return spamdetect_dto.DetectorPriority(0)
}

type stubFeedbackStore struct {
	spamdetect_domain.FeedbackStore
}

func TestGetSpamDetectService_DisabledByDefault(t *testing.T) {
	t.Parallel()

	service, err := NewContainer().GetSpamDetectService()

	require.NoError(t, err)
	assert.False(t, service.IsEnabled(context.Background()))
}

func TestGetSpamDetectService_BuildsBuiltInDetectorsFromConfig(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.serverConfig.Security.SpamDetectEnabled = new(true)
	c.serverConfig.Security.SpamDetectBlocklistPatterns = []string{"casino"}
	c.serverConfig.Security.SpamDetectScoreThreshold = new(0.75)
	c.SetSpamDetectFeedbackStore(&stubFeedbackStore{})

	service, err := c.GetSpamDetectService()

	require.NoError(t, err)
	assert.True(t, service.IsEnabled(t.Context()))
	assert.NotEmpty(t, service.GetDetectors(context.Background()))
}

func TestGetSpamDetectService_BuildsBuiltInDetectorsFromOption(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := newResolvedContainer(t, t.TempDir(), WithSpamDetection(SpamDetectionOptions{
		Enabled:           true,
		ScoreThreshold:    0.8,
		BlocklistPatterns: []string{"casino"},
	}))

	assert.True(t, deref(c.serverConfig.Security.SpamDetectEnabled, false))
	assert.InDelta(t, 0.8, deref(c.serverConfig.Security.SpamDetectScoreThreshold, 0), 1e-9)
	assert.Equal(t, []string{"casino"}, c.serverConfig.Security.SpamDetectBlocklistPatterns)
	assert.InDelta(t, 0.8, c.spamDetectServiceConfig().ScoreThreshold, 1e-9)

	service, err := c.GetSpamDetectService()

	require.NoError(t, err)
	assert.True(t, service.IsEnabled(t.Context()))
}

func TestWithSpamDetection_ZeroThresholdKeepsTheDefault(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := newResolvedContainer(t, t.TempDir(), WithSpamDetection(SpamDetectionOptions{Enabled: true}))

	assert.InDelta(t, spamdetect_dto.DefaultServiceConfig().ScoreThreshold, c.spamDetectServiceConfig().ScoreThreshold, 1e-9)
	assert.Empty(t, c.serverConfig.Security.SpamDetectBlocklistPatterns)
}

func TestWithSpamDetection_OutOfRangeThresholdFailsValidation(t *testing.T) {
	t.Parallel()

	for _, threshold := range []float64{-0.1, 1.5} {
		c := NewContainer(WithSpamDetection(SpamDetectionOptions{
			Enabled:        true,
			ScoreThreshold: threshold,
		}))

		err := c.ValidateProviderConfiguration()

		require.Error(t, err, "threshold %v must be rejected", threshold)
		assert.Contains(t, err.Error(), "spam detection score threshold")
	}
}

func TestGetSpamDetectService_RejectsAnInvalidBlocklistPattern(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.serverConfig.Security.SpamDetectEnabled = new(true)
	c.serverConfig.Security.SpamDetectBlocklistPatterns = []string{"("}

	service, err := c.GetSpamDetectService()

	require.Error(t, err)
	assert.Nil(t, service)
}

func TestGetSpamDetectService_RegistersDetectorsFromOptions(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.AddSpamDetector("custom", &namedSpamDetector{name: "custom"})
	c.SetSpamDetectFeedbackStore(&stubFeedbackStore{})

	service, err := c.GetSpamDetectService()

	require.NoError(t, err)
	assert.Equal(t, []string{"custom"}, service.GetDetectors(context.Background()))
}

func TestGetSpamDetectService_RejectsANilDetector(t *testing.T) {
	runGlobalShutdownOnCleanup(t)

	c := NewContainer()
	c.AddSpamDetector("broken", nil)

	service, err := c.GetSpamDetectService()

	require.ErrorIs(t, err, spamdetect_dto.ErrDetectorNil)
	assert.Nil(t, service)
}

func TestSetSpamDetectService_TakesPrecedence(t *testing.T) {
	t.Parallel()

	override := spamdetect_domain.NewDisabledSpamDetectService()
	c := NewContainer()
	c.SetSpamDetectService(override)

	service, err := c.GetSpamDetectService()

	require.NoError(t, err)
	assert.Same(t, override, service)
}

type stubSpamDetector struct {
	spamdetect_domain.Detector
	name string
}

func (d *stubSpamDetector) Name() string { return d.name }

func (*stubSpamDetector) Signals() []spamdetect_dto.Signal { return nil }

func (*stubSpamDetector) Priority() spamdetect_dto.DetectorPriority {
	return spamdetect_dto.DetectorPriority(0)
}

func (*stubSpamDetector) Mode() spamdetect_dto.DetectorMode { return spamdetect_dto.DetectorMode(0) }

func (*stubSpamDetector) Close(context.Context) error { return nil }

type stubSpamFeedbackStore struct{}

func (stubSpamFeedbackStore) ReportSpam(context.Context, *spamdetect_dto.SubmissionRecord) error {
	return nil
}

func (stubSpamFeedbackStore) ReportHam(context.Context, *spamdetect_dto.SubmissionRecord) error {
	return nil
}

type stubSpamDetectService struct {
	spamdetect_domain.SpamDetectServicePort
}

func TestGetSpamDetectService_BuildsFromRegisteredDetectors(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddSpamDetector("stub", &stubSpamDetector{name: "stub"})
	c.SetSpamDetectFeedbackStore(stubSpamFeedbackStore{})

	service, err := c.GetSpamDetectService()

	require.NoError(t, err)
	require.NotNil(t, service)
	assert.True(t, service.IsEnabled(t.Context()))
	assert.Equal(t, []string{"stub"}, service.GetDetectors(t.Context()))
}

func TestGetSpamDetectService_FailsForNilDetector(t *testing.T) {
	c := newShutdownScopedContainer(t)
	c.AddSpamDetector("broken", nil)

	service, err := c.GetSpamDetectService()

	require.ErrorContains(t, err, `registering spam detection detector "broken"`)
	require.ErrorIs(t, err, spamdetect_dto.ErrDetectorNil)
	assert.Nil(t, service)
}

func TestCreateDefaultSpamDetectService_KeepsExistingService(t *testing.T) {
	c := newShutdownScopedContainer(t)
	provided := &stubSpamDetectService{}
	c.spamdetectService = provided

	c.createDefaultSpamDetectService()

	assert.Same(t, provided, c.spamdetectService)
}
