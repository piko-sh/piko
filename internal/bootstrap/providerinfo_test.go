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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/provider/provider_domain"
)

type stubResourceDescriptor struct {
	provider_domain.ResourceDescriptor
	resourceType string
}

func (d *stubResourceDescriptor) ResourceType() string { return d.resourceType }

func TestAggregateResourceDescriptors_RegistersDescriptorServices(t *testing.T) {
	c := NewContainer()
	sources := []probeRegistration{
		{name: "descriptor", getter: func(*Container) (any, error) { return &stubResourceDescriptor{resourceType: "email"}, nil }},
		{name: "plain", getter: func(*Container) (any, error) { return &stubRegistryService{}, nil }},
		{name: "failing", getter: func(*Container) (any, error) { return nil, assert.AnError }},
	}

	inspector := aggregateResourceDescriptors(c, sources)

	require.NotNil(t, inspector)
	assert.Equal(t, []string{"email"}, inspector.ListResourceTypes(t.Context()))
}

func TestAggregateResourceDescriptors_ReturnsNilWithoutDescriptors(t *testing.T) {
	c := NewContainer()
	sources := []probeRegistration{
		{name: "failing", getter: func(*Container) (any, error) { return nil, assert.AnError }},
	}

	assert.Nil(t, aggregateResourceDescriptors(c, sources))
}

func TestCreateProviderInfoAggregator_FindsDefaultServiceDescriptors(t *testing.T) {
	c := newConfiguredTestContainer(t)

	inspector := createProviderInfoAggregator(c)

	require.NotNil(t, inspector)
	assert.NotEmpty(t, inspector.ListResourceTypes(t.Context()))
}
