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
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"slices"

	"github.com/cespare/xxhash/v2"
	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/safeconv"
)

// virtualisationKey hashes the component source, its virtual module identity and the
// canonical paths and hashed names of its resolved Piko imports.
//
// Takes virtualComp (*annotator_dto.VirtualComponent) which is the component.
//
// Returns string which is the key, or empty when the component's source bytes are not
// known or an import cannot be resolved. An empty key disables the memo for it.
func (vc *virtualisationContext) virtualisationKey(ctx context.Context, virtualComp *annotator_dto.VirtualComponent) string {
	source, ok := vc.graph.AllSourceContents[virtualComp.Source.SourcePath]
	if !ok {
		return ""
	}
	hasher := xxhash.New()
	writeVirtualisationField(hasher, source)
	writeVirtualisationField(hasher, []byte(virtualComp.HashedName))
	writeVirtualisationField(hasher, []byte(virtualComp.CanonicalGoPackagePath))
	writeVirtualisationField(hasher, []byte(virtualComp.VirtualGoFilePath))
	if vc.defaultRenderComponents[virtualComp.HashedName] {
		writeVirtualisationField(hasher, []byte{1})
	} else {
		writeVirtualisationField(hasher, []byte{0})
	}

	imports := slices.Clone(virtualComp.Source.PikoImports)
	slices.SortFunc(imports, func(left, right annotator_dto.PikoImport) int {
		return cmp.Or(cmp.Compare(left.Alias, right.Alias), cmp.Compare(left.Path, right.Path))
	})
	for _, pikoImport := range imports {
		canonicalPath, hashedName, err := vc.resolvePikoImportTarget(ctx, virtualComp.Source.SourcePath, pikoImport.Path)
		if err != nil {
			return ""
		}
		writeVirtualisationField(hasher, []byte(pikoImport.Alias+"\x1f"+pikoImport.Path+"\x1f"+canonicalPath+"\x1f"+hashedName))
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// writeVirtualisationField writes one length-prefixed field.
//
// Takes hasher (*xxhash.Digest) which receives the field.
// Takes field ([]byte) which is the field's bytes.
func writeVirtualisationField(hasher *xxhash.Digest, field []byte) {
	var lengthBytes [8]byte
	binary.LittleEndian.PutUint64(lengthBytes[:], safeconv.IntToUint64(len(field)))
	_, _ = hasher.Write(lengthBytes[:])
	_, _ = hasher.Write(field)
}
