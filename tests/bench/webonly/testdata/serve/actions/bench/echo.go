// Copyright 2026 PolitePixels Limited
// SPDX-License-Identifier: Apache-2.0

package bench

import "piko.sh/piko"

type EchoAction struct{ piko.ActionMetadata }

type Message struct {
	Value string `json:"value"`
}

func (EchoAction) Call(input Message) (Message, error) { return input, nil }
