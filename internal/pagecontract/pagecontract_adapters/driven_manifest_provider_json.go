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

package pagecontract_adapters

import (
	"context"
	"fmt"
	"path/filepath"

	"piko.sh/json"
	"piko.sh/piko/internal/pagecontract/pagecontract_domain"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/safedisk"
)

// JSONManifestProvider implements ManifestProviderPort to load a project manifest from a
// JSON file on disk.
type JSONManifestProvider struct {
	// sandbox provides file system access for reading the manifest file.
	sandbox safedisk.Sandbox

	// factory creates sandboxes with validated paths. When set and sandbox is nil, the
	// factory is used before falling back to a directory-rooted sandbox.
	factory safedisk.Factory

	// sandboxErr is why the sandbox could not be created, reported by Load.
	sandboxErr error

	// manifestFileName is the path to the manifest file within the sandbox.
	manifestFileName string

	// maxBytes is the largest manifest file Load reads.
	maxBytes int64
}

var (
	_ pagecontract_domain.ManifestProviderPort = (*JSONManifestProvider)(nil)
)

// JSONManifestProviderOption sets up a JSONManifestProvider during creation.
type JSONManifestProviderOption func(*JSONManifestProvider)

// NewJSONManifestProvider creates a provider that reads from a JSON manifest file at the
// given path.
//
// Takes manifestPath (string) which is the path to the JSON manifest file.
// Takes opts (...JSONManifestProviderOption) which provides optional configuration such
// as WithJSONManifestSandbox for testing.
//
// Returns *JSONManifestProvider which is ready to read from the given path.
func NewJSONManifestProvider(manifestPath string, opts ...JSONManifestProviderOption) *JSONManifestProvider {
	p := &JSONManifestProvider{
		sandbox:          nil,
		factory:          nil,
		sandboxErr:       nil,
		manifestFileName: filepath.Base(manifestPath),
		maxBytes:         DefaultManifestMaxBytes,
	}

	for _, opt := range opts {
		opt(p)
	}

	if p.sandbox == nil {
		p.sandbox, p.sandboxErr = createManifestSandbox(manifestPath, p.factory, "JSON manifest provider")
	}

	return p
}

// Load reads the manifest.json file from disk, parses it, and returns the Manifest DTO.
//
// Returns *pagecontract_dto.Manifest which contains the parsed manifest data.
// Returns error when the file path is empty, sandbox is unavailable, the file cannot be
// read, or the JSON is malformed.
func (p *JSONManifestProvider) Load(_ context.Context) (*pagecontract_dto.Manifest, error) {
	data, err := readManifestFile(p.sandbox, p.sandboxErr, p.manifestFileName, p.maxBytes)
	if err != nil {
		return nil, err
	}

	var manifest pagecontract_dto.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("failed to parse corrupt manifest file %s: %w", p.manifestFileName, err)
	}

	return &manifest, nil
}

// WithJSONManifestFactory sets the sandbox factory for the JSON manifest provider. When
// no sandbox is injected, the factory is tried before falling back to a read-only sandbox
// rooted at the manifest directory.
//
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths.
//
// Returns JSONManifestProviderOption which configures the provider with the factory.
func WithJSONManifestFactory(factory safedisk.Factory) JSONManifestProviderOption {
	return func(p *JSONManifestProvider) {
		p.factory = factory
	}
}

// createManifestSandbox creates a read-only sandbox for the directory containing the
// manifest file. When factory is non-nil it is used to create the sandbox; otherwise a
// read-only sandbox rooted at that directory is opened directly.
//
// Takes manifestPath (string) which is the path to the manifest file. The parent
// directory is used as the sandbox root.
// Takes factory (safedisk.Factory) which creates sandboxes with validated paths. May be
// nil.
// Takes description (string) which identifies the sandbox in diagnostics.
//
// Returns safedisk.Sandbox which provides read access to the manifest directory.
// Returns error when the sandbox cannot be created.
func createManifestSandbox(manifestPath string, factory safedisk.Factory, description string) (safedisk.Sandbox, error) {
	manifestDir := filepath.Dir(manifestPath)
	if factory != nil {
		return factory.Create(description, manifestDir, safedisk.ModeReadOnly)
	}
	return safedisk.NewSandbox(manifestDir, safedisk.ModeReadOnly)
}

// WithJSONManifestMaxBytes sets the largest manifest file the provider reads.
//
// Takes limit (int64) which is the size limit in bytes. Zero or less keeps the default.
//
// Returns JSONManifestProviderOption which sets the limit.
func WithJSONManifestMaxBytes(limit int64) JSONManifestProviderOption {
	return func(p *JSONManifestProvider) {
		if limit > 0 {
			p.maxBytes = limit
		}
	}
}

// WithJSONManifestSandbox sets a custom sandbox for the JSON manifest provider. Inject a
// mock sandbox to test file system operations.
//
// If not set, a read-only sandbox rooted at the manifest directory is used.
//
// Takes sandbox (safedisk.Sandbox) which provides file system access for reading the
// manifest file.
//
// Returns JSONManifestProviderOption which sets up the provider with the given sandbox.
func WithJSONManifestSandbox(sandbox safedisk.Sandbox) JSONManifestProviderOption {
	return func(p *JSONManifestProvider) {
		p.sandbox = sandbox
	}
}
