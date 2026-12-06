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

package annotator_domain

import (
	"piko.sh/piko/internal/annotator/annotator_dto"
)

// WithTreeRetention releases unretained annotated trees after their component events are
// delivered.
//
// The project result keeps diagnostics, assets and reference-check facts but drops the
// tree and its editor scopes. A caller that will cache or emit a complete result must
// retain the trees it needs.
//
// Takes retention (annotator_dto.TreeRetention) which chooses the trees kept.
//
// Returns AnnotationOption which applies the setting.
func WithTreeRetention(retention annotator_dto.TreeRetention) AnnotationOption {
	return func(o *annotationOptions) {
		o.treeRetention = retention
	}
}

// releaseUnretainedTree replaces a finished component's result with a copy without its
// tree when the run's retention does not keep it.
//
// Takes component (*annotator_dto.VirtualComponent) which was annotated.
// Takes jobResult (*annotationJobResult) which holds its result. Its events must already
// have been delivered. A result without a tree for the component's own source path is
// kept as it is, so the result is still matched to its component as before.
func (o *annotationOptions) releaseUnretainedTree(component *annotator_dto.VirtualComponent, jobResult *annotationJobResult) {
	if o == nil || o.treeRetention.KeepsEveryTree() || component == nil || component.Source == nil || jobResult == nil || jobResult.result == nil {
		return
	}
	tree := jobResult.result.AnnotatedAST
	if tree == nil || tree.SourcePath == nil || *tree.SourcePath != component.Source.SourcePath || o.treeRetention.Keeps(component.Source.SourcePath) {
		return
	}
	jobResult.result = releasedTreeResult(jobResult.result)
}

// releasedTreeResult returns a copy of a component's result without its annotated tree
// and editor scopes. The copy keeps the result's identity and the tree facts recorded
// when the annotation finished.
//
// Takes result (*annotator_dto.AnnotationResult) which is the full result. It is not
// changed, since the sinks may still hold it.
//
// Returns *annotator_dto.AnnotationResult which is the released copy.
func releasedTreeResult(result *annotator_dto.AnnotationResult) *annotator_dto.AnnotationResult {
	released := *result
	released.AnnotatedAST = nil
	released.EditorScopes = nil
	released.TreeReleased = true
	return &released
}
