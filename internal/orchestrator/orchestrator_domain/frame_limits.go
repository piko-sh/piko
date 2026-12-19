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

package orchestrator_domain

import (
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_config_pwk"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema/task_data_pwk"
	"piko.sh/piko/internal/pwkframe"
)

var (
	// taskDataDefault holds the limits registered for payload and result frames.
	taskDataDefault = pwkframe.NewRootDefault(task_data_pwk.SetTaskDataDefaultLimits,
		TaskDataCodec{}.dataLimits)

	// taskConfigDefault holds the limits registered for task config frames.
	taskConfigDefault = pwkframe.NewRootDefault(task_config_pwk.SetTaskConfigDefaultLimits,
		TaskDataCodec{}.configLimits)

	// eventDefault holds the limits registered for event frames.
	eventDefault = pwkframe.NewRootDefault(task_data_pwk.SetEventDefaultLimits, eventLimits)
)

// ConfigureFrameLimits registers the verification limits of every orchestrator frame root
// from the configured task data limits.
//
// Payload, result and config frames use the short header, which carries the schema's
// compatibility ID but no checksum, because the database protects the column. Events
// cross processes, so they keep the default limits and require a checksum. The default
// limits apply on first use when nothing calls it.
//
// Takes codec (TaskDataCodec) whose zero fields keep the defaults.
func ConfigureFrameLimits(codec TaskDataCodec) {
	taskDataDefault.Set(codec.dataLimits())
	taskConfigDefault.Set(codec.configLimits())
	eventDefault.Set(eventLimits())
}

// TaskDataFrameLimits returns a copy of the limits registered for task data frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TaskDataFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return taskDataDefault.Limits(options...)
}

// TaskConfigFrameLimits returns a copy of the limits registered for task config frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func TaskConfigFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return taskConfigDefault.Limits(options...)
}

// EventFrameLimits returns a copy of the limits registered for task event frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func EventFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return eventDefault.Limits(options...)
}

// eventLimits returns the verification limits of event frames.
//
// Returns *wire.VerifyLimits which bounds an event with the default task data limits and
// requires its checksum.
func eventLimits() *wire.VerifyLimits {
	return new(wire.DefaultVerifyLimits(append(eventCodec.dataLimitOptions(), wire.WithRequireChecksum(true))...))
}
