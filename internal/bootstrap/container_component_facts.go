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
	"errors"
	"fmt"

	"piko.sh/piko/internal/coordinator/coordinator_domain"
)

var (
	// errCoordinatorServesNoFacts reports that a coordinator override supplies no component
	// facts.
	errCoordinatorServesNoFacts = errors.New("the coordinator service does not serve component facts")
)

// GetComponentFacts returns the component facts used for the coordinator's build keys.
//
// Returns coordinator_domain.ComponentFactsPort which serves the facts.
// Returns error when the coordinator cannot be created or is an override.
//
// Concurrency: Safe for concurrent use. The facts are read under the container's lock.
func (c *Container) GetComponentFacts() (coordinator_domain.ComponentFactsPort, error) {
	if _, err := c.GetCoordinatorService(); err != nil {
		return nil, fmt.Errorf("getting the coordinator for its component facts: %w", err)
	}
	c.interpretedMu.Lock()
	defer c.interpretedMu.Unlock()
	if c.coordinatorComponentFacts == nil {
		return nil, errCoordinatorServesNoFacts
	}
	return c.coordinatorComponentFacts, nil
}
