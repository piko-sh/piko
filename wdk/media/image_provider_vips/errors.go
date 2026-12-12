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

package image_provider_vips

import (
	"errors"
)

var (
	// ErrVipsShutDown is returned by NewProvider after every earlier provider has been
	// closed. Closing the last provider shuts libvips down for the whole process, and govips
	// cannot start it again, so keep one provider open for as long as the process needs
	// image transforms.
	ErrVipsShutDown = errors.New("image_provider_vips: libvips has been shut down and cannot be restarted")
)
