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

package weather

import (
	"time"

	"piko.sh/piko"
)

type ForecastInput struct{}

type ForecastOutput struct {
	Timestamp   int64  `json:"timestamp"`
	Temperature int    `json:"temperature"`
	Condition   string `json:"condition"`
}

// ForecastAction caches the weather response for ten seconds.
type ForecastAction struct {
	piko.ActionMetadata
}

func (a *ForecastAction) Call(input ForecastInput) (ForecastOutput, error) {
	return ForecastOutput{
		Timestamp:   time.Now().UnixMilli(),
		Temperature: 22,
		Condition:   "Partly Cloudy",
	}, nil
}

// CacheConfig enables response caching. Piko stores the serialised response keyed by
// action name + input, and returns it within the TTL window.
func (a *ForecastAction) CacheConfig() *piko.CacheConfig {
	return &piko.CacheConfig{
		TTL: 10 * time.Second,
	}
}
