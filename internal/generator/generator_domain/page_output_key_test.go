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

package generator_domain

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/midend/midend_dto"
)

func TestPageOutputKey_ChangesForEveryEmissionPolicyField(t *testing.T) {
	t.Parallel()

	component := &annotator_dto.VirtualComponent{
		HashedName:             "pages_home_1234",
		Source:                 &annotator_dto.ParsedComponent{SourcePath: "/project/pages/home.pk"},
		VirtualGoFilePath:      "/project/dist/pages/pages_home_1234/home.go",
		CanonicalGoPackagePath: "example/dist/pages/pages_home_1234",
	}

	baseScope := pageOutputScope{
		buildIdentity: "build-v1",
		baseDir:       "/project",
		moduleName:    "example",
		policy:        generator_dto.ProductionPolicy(generator_dto.EmissionSettings{}),
	}

	baseKey, ok := baseScope.keyOf("entry-hash", component)
	require.True(t, ok)

	repeatKey, ok := baseScope.keyOf("entry-hash", component)
	require.True(t, ok)
	assert.Equal(t, baseKey, repeatKey)

	interpretedScope := baseScope
	interpretedScope.policy = generator_dto.InterpretedPolicy(generator_dto.EmissionSettings{})
	interpretedKey, ok := interpretedScope.keyOf("entry-hash", component)
	require.True(t, ok)
	assert.NotEqual(t, baseKey, interpretedKey, "Origin must affect PageOutputKey")

	i18nScope := baseScope
	i18nScope.i18nEnabled = true
	i18nKey, ok := i18nScope.keyOf("entry-hash", component)
	require.True(t, ok)
	assert.NotEqual(t, baseKey, i18nKey, "I18nEnabled must affect PageOutputKey")

	settingsType := reflect.TypeFor[generator_dto.EmissionSettings]()
	for field := range settingsType.Fields() {
		t.Run("field_"+field.Name, func(t *testing.T) {
			t.Parallel()

			mutatedSettings := generator_dto.EmissionSettings{}
			fieldValue := reflect.ValueOf(&mutatedSettings).Elem().FieldByIndex(field.Index)
			switch fieldValue.Type() {
			case reflect.TypeFor[midend_dto.ComponentKinds]():
				fieldValue.SetUint(uint64(midend_dto.AllKinds))
			case reflect.TypeFor[bool]():
				fieldValue.SetBool(true)
			case reflect.TypeFor[midend_dto.TargetSelection]():
				targets := midend_dto.TargetSelection{}.With(midend_dto.TargetHTML, midend_dto.KindsOf(midend_dto.ComponentPage))
				fieldValue.Set(reflect.ValueOf(targets))
			case reflect.TypeFor[midend_dto.DisabledPasses]():
				fieldValue.Set(reflect.ValueOf(midend_dto.NewDisabledPasses(midend_dto.PassFoldClassObjects)))
			default:
				require.Failf(
					t,
					"unhandled EmissionSettings field",
					"unhandled EmissionSettings field %s of type %s: update TestPageOutputKey_ChangesForEveryEmissionPolicyField and writeEmissionPolicyFields",
					field.Name,
					fieldValue.Type(),
				)
			}

			mutatedScope := baseScope
			mutatedScope.policy = generator_dto.ProductionPolicy(mutatedSettings)
			mutatedKey, valid := mutatedScope.keyOf("entry-hash", component)
			require.True(t, valid)
			assert.NotEqual(t, baseKey, mutatedKey, "toggling %s must change PageOutputKey", field.Name)
		})
	}
}
