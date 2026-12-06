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

package generator_adapters

import (
	"context"
	"fmt"
	"path"
	"path/filepath"

	"piko.sh/goastutil"
	"piko.sh/piko/internal/collection/collection_domain"
	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_dto"
	"piko.sh/piko/internal/logger/logger_domain"
)

const (
	// collectionsDirName is the directory under the output directory that holds one
	// generated Go package per static collection.
	collectionsDirName = "collections"

	// collectionPackageHashFormat joins a sanitised collection name to a short hash of the
	// name it was sanitised from, so two collections whose names sanitise alike still get
	// separate packages.
	collectionPackageHashFormat = "%s_%s"
)

// DrivenCollectionEmitter implements CollectionEmitterPort.
//
// This adapter produces static collection files. It turns collection items into
// FlatBuffer binary format and creates a Go wrapper file with an embed directive, staging
// both for dist/collections/{package}/. It writes nothing. The generation commit does. It
// uses a port for serialisation to keep the generator separate from the FlatBuffers
// details.
type DrivenCollectionEmitter struct {
	// encoder converts collection items to binary format.
	encoder collection_domain.CollectionEncoderPort

	// moduleName is the Go module name from go.mod (e.g. a GitHub-hosted module path such as
	// "example.com/user/project").
	moduleName string
}

// NewDrivenCollectionEmitter creates a new collection emitter instance.
//
// Takes encoder (collection_domain.CollectionEncoderPort) which encodes collection data.
// Takes moduleName (string) which specifies the Go module name for import paths.
//
// Returns *DrivenCollectionEmitter which is the configured emitter ready for use.
func NewDrivenCollectionEmitter(
	encoder collection_domain.CollectionEncoderPort,
	moduleName string,
) *DrivenCollectionEmitter {
	return &DrivenCollectionEmitter{
		encoder:    encoder,
		moduleName: moduleName,
	}
}

// EmitCollection produces the binary and Go wrapper files for a static collection.
//
// Workflow:
//  1. Serialise items to binary using the encoder port
//  2. Stage the binary as data.bin
//  3. Generate the Go wrapper file with //go:embed and init()
//  4. Stage the wrapper as generated.go
//
// Takes collectionName (string) which identifies the collection to generate.
// Takes items ([]collection_dto.ContentItem) which contains the data to embed.
//
// Returns generator_domain.EmittedCollection which holds the full Go package path and the
// staged files.
// Returns error when encoding fails.
func (e *DrivenCollectionEmitter) EmitCollection(
	ctx context.Context,
	collectionName string,
	items []collection_dto.ContentItem,
) (generator_domain.EmittedCollection, error) {
	_, l := logger_domain.From(ctx, log)

	packageName, renamed := collectionPackageName(collectionName)
	if renamed {
		l.Warn(ctx, "Collection name is not usable as a Go package name; the generated package and directory were renamed",
			logger_domain.String("collection", collectionName),
			logger_domain.String("package", packageName))
	}

	binaryData, err := e.encoder.EncodeCollection(items)
	if err != nil {
		return generator_domain.EmittedCollection{}, fmt.Errorf("failed to encode collection %q: %w", collectionName, err)
	}

	collectionDir := collectionStagedDir(packageName)
	return generator_domain.EmittedCollection{
		PackagePath: filepath.Join(e.moduleName, "dist", collectionsDirName, packageName),
		Files: []generator_domain.StagedFile{
			{Path: path.Join(collectionDir, "data.bin"), Content: binaryData},
			{Path: path.Join(collectionDir, "generated.go"), Content: []byte(e.generateGoWrapper(packageName, collectionName))},
		},
	}, nil
}

// collectionStagedDir returns the staged directory of a collection package, relative to
// the project root.
//
// Takes packageName (string) which is the collection's Go package name.
//
// Returns string which is dist/collections/{packageName}.
func collectionStagedDir(packageName string) string {
	return path.Join("dist", collectionsDirName, packageName)
}

// collectionPackageName maps a collection name onto the Go package name, and the
// directory name, its generated wrapper uses.
//
// The p-collection attribute is free text: it reaches the emitter exactly as the author
// typed it, so "blog-posts", "2024 posts", "range" and "../x" all arrive as-is and used
// to be written straight into a "package" clause and a directory name, producing a
// package that could not compile or a directory nobody meant to create. A name that is
// already a legal, non-predeclared identifier is kept, which leaves every ordinary
// collection's output byte-for-byte unchanged. Anything else is reduced to a legal
// package name and given a short hash of the original, because sanitising alone folds
// "blog-posts" and "blog.posts" onto one package that two collections would then fight
// over.
//
// The raw name stays the runtime registration key, so renaming the package never changes
// what a template asks for.
//
// Takes collectionName (string) which is the raw p-collection attribute value.
//
// Returns string which is a legal Go package name, also safe as a directory name.
// Returns bool which is true when the raw name could not be used as it stood.
func collectionPackageName(collectionName string) (string, bool) {
	if goastutil.IsValidGoIdentifier(collectionName) &&
		!goastutil.IsGoPredeclared(collectionName) &&
		!goastutil.IsGoPackageNameReserved(collectionName) {
		return collectionName, false
	}
	sanitised := fmt.Sprintf(
		collectionPackageHashFormat,
		goastutil.SanitiseGoPackageName(collectionName),
		goastutil.ShortHash(collectionName),
	)
	return sanitised, true
}

// generateGoWrapper creates the Go source code for the collection wrapper.
//
// Takes packageName (string) which is the package clause for the generated file.
// Takes collectionName (string) which is the raw registry key the runtime registers the
// blob under, written as a quoted literal so any character in it is escaped.
//
// Returns string which contains the complete Go source file.
//
// The generated file:
//   - Uses //go:embed to embed data.bin into the binary
//   - Registers the blob with the runtime registry in init()
//   - Is minimal and contains no business logic
func (*DrivenCollectionEmitter) generateGoWrapper(packageName, collectionName string) string {
	return generator_dto.AnalysisBuildConstraint + fmt.Sprintf(`// Code generated by Piko. DO NOT EDIT.
// This file embeds the binary collection data and registers it with the
// runtime.

package %s

import (
	"context"
	_ "embed"
	pikoruntime "piko.sh/piko/wdk/runtime"
)

//go:embed data.bin
var collectionBlob []byte

func init() {
	pikoruntime.RegisterStaticCollectionBlob(context.Background(), %q, collectionBlob)
}
`, packageName, collectionName)
}
