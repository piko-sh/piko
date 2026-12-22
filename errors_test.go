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

package piko

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"piko.sh/piko/internal/daemon/daemon_dto"
	"piko.sh/piko/internal/templater/templater_dto"
)

func TestIsDevelopmentMode_ReadsTheRequestContext(t *testing.T) {
	t.Parallel()

	developmentContext := daemon_dto.AcquirePikoRequestCtx()
	t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(developmentContext) })
	developmentContext.DevelopmentMode = true

	productionContext := daemon_dto.AcquirePikoRequestCtx()
	t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(productionContext) })

	testCases := []struct {
		name    string
		request func(t *testing.T) *RequestData
		want    bool
	}{
		{name: "a nil request", request: func(*testing.T) *RequestData { return nil }, want: false},
		{name: "a request without a context", request: func(*testing.T) *RequestData {
			return templater_dto.NewRequestDataBuilder().Build()
		}, want: false},
		{name: "a context without request state", request: func(t *testing.T) *RequestData {
			return templater_dto.NewRequestDataBuilder().WithContext(t.Context()).Build()
		}, want: false},
		{name: "a development request", request: func(t *testing.T) *RequestData {
			return templater_dto.NewRequestDataBuilder().WithContext(daemon_dto.WithPikoRequestCtx(t.Context(), developmentContext)).Build()
		}, want: true},
		{name: "a production request", request: func(t *testing.T) *RequestData {
			return templater_dto.NewRequestDataBuilder().WithContext(daemon_dto.WithPikoRequestCtx(t.Context(), productionContext)).Build()
		}, want: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, testCase.want, IsDevelopmentMode(testCase.request(t)))
		})
	}
}

func TestIsDevelopmentMode(t *testing.T) {
	t.Parallel()

	requestWithMode := func(developmentMode bool) *RequestData {
		pctx := daemon_dto.AcquirePikoRequestCtx()
		t.Cleanup(func() { daemon_dto.ReleasePikoRequestCtx(pctx) })
		pctx.DevelopmentMode = developmentMode
		request := templater_dto.NewRequestDataBuilder().
			WithContext(daemon_dto.WithPikoRequestCtx(t.Context(), pctx)).
			Build()
		t.Cleanup(request.Release)
		return request
	}

	assert.False(t, IsDevelopmentMode(nil), "a nil request is not in development mode")
	assert.False(t, IsDevelopmentMode(collectionRequest(t, nil)), "a request without runtime mode information is not")
	assert.False(t, IsDevelopmentMode(requestWithMode(false)))
	assert.True(t, IsDevelopmentMode(requestWithMode(true)))
}
