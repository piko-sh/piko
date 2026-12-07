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

package midend_dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestComponentKinds_HoldsOnlyItsMembers(t *testing.T) {
	t.Parallel()

	pages := KindsOf(ComponentPage, ComponentPartial)

	assert.True(t, pages.Has(ComponentPage))
	assert.True(t, pages.Has(ComponentPartial))
	assert.False(t, pages.Has(ComponentEmail))
	assert.False(t, pages.Has(ComponentPDF))
	assert.False(t, NoKinds.Has(ComponentPage))
	for kind := ComponentPage; kind <= ComponentPDF; kind++ {
		assert.True(t, AllKinds.Has(kind), "AllKinds holds %s", kind)
	}
}

func TestComponentKinds_WithoutRemovesTheOtherSet(t *testing.T) {
	t.Parallel()

	assert.Equal(t, KindsOf(ComponentEmail, ComponentPDF), AllKinds.Without(KindsOf(ComponentPage, ComponentPartial)))
	assert.Equal(t, NoKinds, NoKinds.Without(AllKinds))
}

func TestComponentKinds_StringNamesTheKindsInOrder(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "page+partial+email+pdf", AllKinds.String())
	assert.Equal(t, "email", KindsOf(ComponentEmail).String())
	assert.Equal(t, "none", NoKinds.String())
}

func TestComponentKind_StringNamesEachKind(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "page", ComponentPage.String())
	assert.Equal(t, "partial", ComponentPartial.String())
	assert.Equal(t, "email", ComponentEmail.String())
	assert.Equal(t, "pdf", ComponentPDF.String())
	assert.Equal(t, "unset", ComponentKind(0).String())
	assert.Equal(t, "unset", ComponentKind(99).String())
}
