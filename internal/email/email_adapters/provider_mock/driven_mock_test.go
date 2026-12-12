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

package provider_mock

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/email/email_dto"
	"piko.sh/piko/internal/healthprobe/healthprobe_dto"
)

func TestMockEmailProvider_SendAndBulkRecording(t *testing.T) {
	t.Parallel()

	provider := NewMockEmailProvider()
	assert.Equal(t, "mock", provider.GetProviderType())
	assert.Equal(t, "EmailProvider (Mock)", provider.Name())
	assert.Contains(t, provider.GetProviderMetadata(), "description")
	assert.False(t, provider.SupportsBulkSending())

	provider.SetSupportsBulk(true)
	assert.True(t, provider.SupportsBulkSending())

	params := &email_dto.SendParams{Subject: "Welcome"}
	require.NoError(t, provider.Send(t.Context(), params))
	require.NoError(t, provider.Send(t.Context(), nil))

	params.Subject = "Mutated"
	calls := provider.GetSendCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, "Welcome", calls[0].Subject, "recorded params must be copied")
	assert.Equal(t, 2, provider.GetSendCallCount())

	batch := []*email_dto.SendParams{{Subject: "One"}, nil, {Subject: "Two"}}
	require.NoError(t, provider.SendBulk(t.Context(), batch))
	bulkCalls := provider.GetBulkSendCalls()
	require.Len(t, bulkCalls, 1)
	assert.Len(t, bulkCalls[0], 2)
	assert.Equal(t, 1, provider.GetBulkSendCallCount())
}

func TestMockEmailProvider_ErrorsHealthAndReset(t *testing.T) {
	t.Parallel()

	provider := NewMockEmailProvider()
	sendErr := errors.New("send failed")
	bulkErr := errors.New("bulk failed")

	provider.SetSendError(sendErr)
	provider.SetBulkSendError(bulkErr)

	assert.ErrorIs(t, provider.Send(t.Context(), &email_dto.SendParams{Subject: "Fail"}), sendErr)
	assert.ErrorIs(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{{Subject: "Fail"}}), bulkErr)

	status := provider.Check(t.Context(), healthprobe_dto.CheckTypeReadiness)
	assert.Equal(t, healthprobe_dto.StateHealthy, status.State)
	assert.Equal(t, provider.Name(), status.Name)
	require.NoError(t, provider.Close(t.Context()))

	provider.Reset()
	assert.Empty(t, provider.GetSendCalls())
	assert.Empty(t, provider.GetBulkSendCalls())
	assert.Zero(t, provider.GetSendCallCount())
	assert.Zero(t, provider.GetBulkSendCallCount())
	require.NoError(t, provider.Send(t.Context(), &email_dto.SendParams{Subject: "Recovered"}))
	require.NoError(t, provider.SendBulk(t.Context(), []*email_dto.SendParams{{Subject: "Recovered"}}))
}
