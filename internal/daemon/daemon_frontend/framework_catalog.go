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

//go:build !js

package daemon_frontend

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
)

const (
	// VariantUnminified names a readable bundle, the one development builds send.
	VariantUnminified = "unminified"

	// VariantMinified names the production build of a module (ppframework.<name>.min.es.js),
	// which production sends at the unminified bundle's URL.
	VariantMinified = "minified"

	// minifiedModuleSuffix ends the file name of a module's production build.
	minifiedModuleSuffix = ".min.es.js"
)

// The catalog contains only immutable files embedded at build time and is shared by
// servers and generators. Loading it at first use keeps package startup allocation-free.
var catalog struct {
	once   sync.Once
	assets []FrameworkAsset
}

// FrameworkVariants returns all built-in JS variants, in path order.
func FrameworkVariants() []FrameworkAsset {
	catalog.once.Do(func() {
		files, err := EmbeddedFrontendTemplates.ReadDir("built")
		if err != nil {
			panic(err)
		}
		for _, file := range files {
			name := file.Name()
			if !strings.HasSuffix(name, ".js") {
				continue
			}
			assetPath := "built/" + name
			data, err := EmbeddedFrontendTemplates.ReadFile(assetPath)
			if err != nil {
				panic(err)
			}
			sum := sha256.Sum256(data)
			digest := hex.EncodeToString(sum[:])
			stable := name
			variant := VariantUnminified
			switch {
			case strings.HasSuffix(name, minifiedModuleSuffix):
				// the production build of a module answers at its unminified twin's URL
				// (CoreRuntimeBuild.ServedFileName), so it shares that stable URL
				stable = strings.TrimSuffix(name, minifiedModuleSuffix) + ".es.js"
				variant = VariantMinified
				variant = "minified"
			case strings.HasSuffix(name, ".min.umd.js"):
				variant = "minified-umd"
			case strings.HasSuffix(name, ".min.js"):
				variant = "minified-script"
			}
			suffix := ".js"
			if strings.HasSuffix(stable, ".es.js") {
				suffix = ".es.js"
			}
			immutable := strings.TrimSuffix(stable, suffix) + "." + digest[:16] + suffix
			catalog.assets = append(catalog.assets, FrameworkAsset{
				Path: assetPath, ServedURL: "/_piko/dist/" + stable, ImmutableURL: "/_piko/dist/" + immutable,
				Variant: variant, SHA256: digest, Integrity: loadAssetSRI(context.Background(), assetPath, data),
			})
		}
	})
	return slices.Clone(catalog.assets)
}
