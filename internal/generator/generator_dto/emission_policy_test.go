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

package generator_dto

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/midend/midend_dto"
)

func TestNamedPoliciesValidate(t *testing.T) {
	t.Parallel()

	settings := EmissionSettings{StaticHoisting: midend_dto.AllKinds, Prerendering: midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial)}
	for _, policy := range []EmissionPolicy{ProductionPolicy(settings), InterpretedPolicy(settings), PlaygroundPolicy()} {
		require.NoError(t, policy.Validate(), policy.Origin.String())
	}
	require.ErrorIs(t, EmissionPolicy{}.Validate(), ErrNoEmissionPolicy)
	require.ErrorIs(t, EmissionPolicy{Origin: EmissionOrigin(99)}.Validate(), ErrNoEmissionPolicy)
}

func TestProductionPolicyCarriesEverySetting(t *testing.T) {
	t.Parallel()

	settings := EmissionSettings{
		StaticHoisting:      midend_dto.AllKinds,
		Prerendering:        midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
		FoldClassObjects:    midend_dto.AllKinds,
		FoldStyleObjects:    midend_dto.AllKinds,
		StripHTMLComments:   true,
		DwarfLineDirectives: true,
		FormatGeneratedCode: true,
		VerifyGeneratedCode: true,
	}

	assert.Equal(t, EmissionPolicy{EmissionSettings: settings, Origin: OriginProduction}, ProductionPolicy(settings))
}

func TestPolicyDifferencesFromProductionAreNamed(t *testing.T) {
	t.Parallel()

	settings := EmissionSettings{
		StaticHoisting:      midend_dto.AllKinds,
		Prerendering:        midend_dto.KindsOf(midend_dto.ComponentPage, midend_dto.ComponentPartial),
		FoldClassObjects:    midend_dto.AllKinds,
		FoldStyleObjects:    midend_dto.AllKinds,
		StripHTMLComments:   true,
		DwarfLineDirectives: true,
		FormatGeneratedCode: true,
		VerifyGeneratedCode: true,
	}
	production := ProductionPolicy(settings)

	tests := []struct {
		name   string
		want   []string
		policy EmissionPolicy
	}{
		{name: "production", policy: production, want: []string{}},
		{name: "interpreted", policy: InterpretedPolicy(settings), want: []string{"Origin"}},
		{
			name:   "playground",
			policy: PlaygroundPolicy(),
			want: []string{
				"Origin", "Prerendering", "StripHTMLComments", "DwarfLineDirectives",
				"FormatGeneratedCode", "VerifyGeneratedCode",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.want, tt.policy.DifferencesFrom(production))
		})
	}
}

func TestPolicyDifferencesFromNamesEverySetting(t *testing.T) {
	t.Parallel()

	reference := ProductionPolicy(EmissionSettings{})
	for field := range reflect.TypeFor[EmissionSettings]().Fields() {
		t.Run(field.Name, func(t *testing.T) {
			t.Parallel()
			changed := reference
			turnSettingOn(t, reflect.ValueOf(&changed.EmissionSettings).Elem().FieldByIndex(field.Index))

			assert.Equal(t, []string{field.Name}, changed.DifferencesFrom(reference))
		})
	}
}

func TestEmissionOriginString(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "production", OriginProduction.String())
	assert.Equal(t, "interpreted", OriginInterpreted.String())
	assert.Equal(t, "playground", OriginPlayground.String())
	assert.Equal(t, "unset", OriginUnset.String())
}

func turnSettingOn(t *testing.T, setting reflect.Value) {
	t.Helper()
	switch setting.Type() {
	case reflect.TypeFor[bool]():
		setting.SetBool(true)
	case reflect.TypeFor[midend_dto.ComponentKinds]():
		setting.SetUint(uint64(midend_dto.AllKinds))
	case reflect.TypeFor[midend_dto.TargetSelection]():
		setting.Set(reflect.ValueOf(midend_dto.TargetSelection{}.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))))
	case reflect.TypeFor[midend_dto.DisabledPasses]():
		setting.Set(reflect.ValueOf(midend_dto.NewDisabledPasses(midend_dto.PassFoldClassObjects)))
	default:
		require.Failf(t, "unknown setting type", "emission settings are switches or component kinds, not %s", setting.Type())
	}
}
