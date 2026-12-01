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

package coordinator_dto

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

// NewFullBuild requests annotation of all supplied entry points.
//
// Takes entries ([]annotator_dto.EntryPoint) which lists every entry point in the build.
// Takes causation (string) which identifies the cause.
//
// Returns PreparedRequest which selects a full project build.
func NewFullBuild(entries []annotator_dto.EntryPoint, causation string) PreparedRequest {
	return PreparedRequest{
		kind:           RequestFull,
		entries:        entries,
		all:            nil,
		resolver:       nil,
		causation:      causation,
		faultTolerant:  false,
		componentSink:  annotator_dto.AnnotatedComponentSink{},
		treeDemand:     nil,
		statsSink:      nil,
		changeSet:      nil,
		treeRetention:  annotator_dto.TreeRetention{},
		parseRetention: annotator_dto.ParseRetention{},
		lifetime:       ResultKept,
	}
}

// NewOneShotBuild requests annotation of all supplied entry points for a caller that uses
// the result once, such as a production build, which emits each component as its
// annotation arrives and never reads the trees again.
//
// The coordinator never coalesces, caches, records or publishes the result, and each
// freshly annotated tree is released once its component's events have reached the
// request's sink. The result keeps every other fact. Components served from earlier
// builds keep their trees.
//
// Takes entries ([]annotator_dto.EntryPoint) which lists every entry point in the build.
// Takes causation (string) which identifies the cause.
//
// Returns PreparedRequest which selects a used-once full project build.
func NewOneShotBuild(entries []annotator_dto.EntryPoint, causation string) PreparedRequest {
	request := NewFullBuild(entries, causation)
	request.lifetime = ResultUsedOnce
	return request
}

// NewTargetedBuild requests annotation of changed entry points using project-wide
// introspection.
//
// Takes changed ([]annotator_dto.EntryPoint) which lists the entry points to rebuild.
// Takes all ([]annotator_dto.EntryPoint) which lists the entry points used for
// project-wide introspection.
// Takes causation (string) which identifies the cause.
//
// Returns PreparedRequest which selects a targeted build and preserves the last full
// result.
func NewTargetedBuild(changed, all []annotator_dto.EntryPoint, causation string) PreparedRequest {
	return PreparedRequest{
		kind:           RequestTargeted,
		entries:        changed,
		all:            all,
		resolver:       nil,
		causation:      causation,
		faultTolerant:  false,
		componentSink:  annotator_dto.AnnotatedComponentSink{},
		treeDemand:     nil,
		statsSink:      nil,
		changeSet:      nil,
		treeRetention:  annotator_dto.TreeRetention{},
		parseRetention: annotator_dto.ParseRetention{},
		lifetime:       ResultKept,
	}
}

// NewEditorAnalysis requests fault-tolerant analysis of the editor's module.
//
// Takes entries ([]annotator_dto.EntryPoint) which lists the module's entry points.
// Takes resolver (resolver_domain.ResolverPort) which resolves the editor's module.
// Takes causation (string) which identifies the cause.
//
// Returns PreparedRequest which selects full-module editor analysis.
func NewEditorAnalysis(entries []annotator_dto.EntryPoint, resolver resolver_domain.ResolverPort, causation string) PreparedRequest {
	return PreparedRequest{
		kind:           RequestEditor,
		entries:        entries,
		all:            nil,
		resolver:       resolver,
		causation:      causation,
		faultTolerant:  true,
		componentSink:  annotator_dto.AnnotatedComponentSink{},
		treeDemand:     nil,
		statsSink:      nil,
		changeSet:      nil,
		treeRetention:  annotator_dto.TreeRetention{},
		parseRetention: annotator_dto.ParseRetention{},
		lifetime:       ResultKept,
	}
}

// NewEditorTargetedAnalysis requests fault-tolerant analysis of selected editor entry
// points using project-wide introspection.
//
// Takes changed ([]annotator_dto.EntryPoint) which lists the entry points to analyse.
// Takes all ([]annotator_dto.EntryPoint) which lists the entry points used for
// project-wide introspection.
// Takes resolver (resolver_domain.ResolverPort) which resolves the editor's module.
// Takes causation (string) which identifies the cause.
//
// Returns PreparedRequest which selects targeted editor analysis and preserves the last
// full result.
func NewEditorTargetedAnalysis(changed, all []annotator_dto.EntryPoint, resolver resolver_domain.ResolverPort, causation string) PreparedRequest {
	return PreparedRequest{
		kind: RequestEditorTargeted, entries: changed, all: all, resolver: resolver,
		causation: causation, faultTolerant: true, componentSink: annotator_dto.AnnotatedComponentSink{}, treeDemand: nil, statsSink: nil, changeSet: nil,
		treeRetention:  annotator_dto.TreeRetention{},
		parseRetention: annotator_dto.ParseRetention{},
		lifetime:       ResultKept,
	}
}
