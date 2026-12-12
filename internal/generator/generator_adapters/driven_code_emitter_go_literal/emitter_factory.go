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

package driven_code_emitter_go_literal

import (
	"errors"

	"piko.sh/piko/internal/generator/generator_domain"
)

// EmitterFactory creates go_literal emitter instances. It implements
// CodeEmitterFactoryPort.
type EmitterFactory struct{}

var (
	_ generator_domain.CodeEmitterFactoryPort = (*EmitterFactory)(nil)

	// errNoOptimisedTemplate reports an emission called without the optimisation stage's
	// result.
	errNoOptimisedTemplate = errors.New("emission needs the optimisation stage's result")

	// ErrTargetNotLowered reports an unsupported emission target.
	ErrTargetNotLowered = errors.New("the emitter does not lower this target yet")
)

// NewEmitterFactory creates a new emitter factory.
//
// Returns *EmitterFactory which is the new factory instance.
func NewEmitterFactory() *EmitterFactory {
	return &EmitterFactory{}
}

// NewEmitter creates and returns a new emitter instance that satisfies the factory's
// contract.
//
// Returns generator_domain.CodeEmitterPort which is the emitter instance.
func (*EmitterFactory) NewEmitter() generator_domain.CodeEmitterPort {
	return NewEmitter()
}
