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

package models

func normalise(name string) string {
	return name
}

type Profile struct {
	Name  string `json:"name"`
	Email string
	Level Level
}

func (p Profile) Greeting() string {
	return "Hello, " + p.Name
}

func (p Profile) Initials() string {
	return p.Name[:1]
}

type Level int

func First[T any](values []T) T {
	return values[0]
}

func NewProfile() Profile {
	return Profile{Name: normalise("Alice"), Email: "alice@example.com", Level: 1}
}
