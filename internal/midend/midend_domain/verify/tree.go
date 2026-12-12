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

package verify

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"

	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/midend/midend_domain/analysis"
	"piko.sh/piko/internal/midend/midend_dto"
)

const (
	// hashFieldSeparator distinguishes field boundaries in snapshot hashes.
	hashFieldSeparator byte = 0xff

	// hashNilMarker distinguishes nil pointers and absent expressions.
	hashNilMarker byte = 0xfe

	// decimalBase is the base used when hashing signed integer values.
	decimalBase = 10
)

var (
	// ErrInputMutated reports that a midend pass modified the frozen input AST in place
	// instead of copying on write.
	ErrInputMutated = errors.New("frozen input template AST was mutated in place")

	// ErrNilTreeUnit reports a nil TreeUnit passed to VerifyTree.
	ErrNilTreeUnit = errors.New("tree unit is nil")

	// ErrNilTemplateNode reports a nil child or root pointer inside a template.
	ErrNilTemplateNode = errors.New("template contains a nil node")

	// ErrInvalidIfChain reports broken, unlinked or mismatched conditional chain metadata.
	ErrInvalidIfChain = errors.New("template contains an invalid conditional chain")

	// ErrInvalidAttributePlan reports an AttributePlan whose cached slot counts do not match
	// its Slots slice.
	ErrInvalidAttributePlan = errors.New("attribute plan slot counts do not match slots")
)

// TreeSnapshot records a deterministic fingerprint of a frozen TemplateAST before
// compilation so VerifyUnchanged can prove no pass mutated the input.
type TreeSnapshot struct {
	// rootPtrs records the exact root slice pointers present at capture time.
	rootPtrs []*ast_domain.TemplateNode

	// fingerprint is the FNV-1a 64-bit hash of the frozen tree contents.
	fingerprint uint64

	// nodeCount records the total visited nodes at capture time.
	nodeCount int

	// wasNil reports whether the captured template pointer was nil.
	wasNil bool
}

// VerifyUnchanged recomputes the fingerprint of template and fails with ErrInputMutated
// if any root pointer, attribute, directive, key or child changed since
// CaptureTreeSnapshot.
//
// Takes template (*ast_domain.TemplateAST) which is the original input tree.
//
// Returns error which wraps ErrInputMutated when any change is detected.
func (snapshot *TreeSnapshot) VerifyUnchanged(template *ast_domain.TemplateAST) error {
	if snapshot == nil {
		return nil
	}
	if snapshot.wasNil {
		if template != nil {
			return fmt.Errorf("expected nil template: %w", ErrInputMutated)
		}
		return nil
	}
	if template == nil {
		return fmt.Errorf("input template became nil: %w", ErrInputMutated)
	}
	if len(template.RootNodes) != len(snapshot.rootPtrs) {
		return fmt.Errorf("root count changed from %d to %d: %w", len(snapshot.rootPtrs), len(template.RootNodes), ErrInputMutated)
	}
	for index := range snapshot.rootPtrs {
		if template.RootNodes[index] != snapshot.rootPtrs[index] {
			return fmt.Errorf("root pointer %d changed: %w", index, ErrInputMutated)
		}
	}
	hasher := fnv.New64a()
	count, err := hashTemplateAST(hasher, template)
	if err != nil {
		return err
	}
	if count != snapshot.nodeCount || hasher.Sum64() != snapshot.fingerprint {
		return fmt.Errorf("tree contents changed (nodes %d -> %d): %w", snapshot.nodeCount, count, ErrInputMutated)
	}
	return nil
}

// treeVerifyState tracks observed conditional chains while verifying a TreeUnit.
type treeVerifyState struct {
	// observedChains records every p-if chain seen in the AST keyed by ChainID.
	observedChains map[uint32]*observedIfChain
}

// observedIfChain summarises one verified conditional chain from the AST.
type observedIfChain struct {
	// branches counts total branches (p-if, p-else-if, p-else) in this chain.
	branches int

	// hasElse reports whether the chain ended with p-else.
	hasElse bool
}

// verifySiblings validates one sibling list and recurses into child subtrees.
//
// Takes siblings ([]*ast_domain.TemplateNode) which is the sibling slice.
// Takes depth (int) which is the current nesting depth.
//
// Returns error which is non-nil when depth exceeds MaxCloneDepth, a node is nil or a
// chain is invalid.
func (state *treeVerifyState) verifySiblings(siblings []*ast_domain.TemplateNode, depth int) error {
	if depth > ast_domain.MaxCloneDepth {
		return fmt.Errorf("tree depth %d exceeds limit: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	var activeChainID uint32
	var activeChain *observedIfChain

	for index, node := range siblings {
		if node == nil {
			return fmt.Errorf("nil node at depth %d index %d: %w", depth, index, ErrNilTemplateNode)
		}
		var err error
		activeChainID, activeChain, err = state.advanceIfChain(node, activeChainID, activeChain)
		if err != nil {
			return err
		}
		if len(node.Children) > 0 {
			if childErr := state.verifySiblings(node.Children, depth+1); childErr != nil {
				return childErr
			}
		}
	}
	return nil
}

// advanceIfChain validates conditional directive ChainID linkage on one sibling.
//
// Takes node (*ast_domain.TemplateNode) which is the current sibling.
// Takes activeChainID (uint32) which is the currently open ChainID, or zero.
// Takes activeChain (*observedIfChain) which is the currently open chain.
//
// Returns uint32 which holds the updated active ChainID.
// Returns *observedIfChain which holds the updated active chain.
// Returns error which wraps ErrInvalidIfChain when linkage is invalid.
func (state *treeVerifyState) advanceIfChain(
	node *ast_domain.TemplateNode,
	activeChainID uint32,
	activeChain *observedIfChain,
) (uint32, *observedIfChain, error) {
	if ifDir := node.GetDirective(ast_domain.DirectiveIf); ifDir != nil {
		return state.verifyIfHead(node, ifDir)
	}
	if elseIfDir := node.GetDirective(ast_domain.DirectiveElseIf); elseIfDir != nil {
		if err := verifyContinuationBranch(node, elseIfDir, "p-else-if", activeChainID, activeChain); err != nil {
			return 0, nil, err
		}
		activeChain.branches++
		return activeChainID, activeChain, nil
	}
	if elseDir := node.GetDirective(ast_domain.DirectiveElse); elseDir != nil {
		if err := verifyContinuationBranch(node, elseDir, "p-else", activeChainID, activeChain); err != nil {
			return 0, nil, err
		}
		activeChain.branches++
		activeChain.hasElse = true
		return 0, nil, nil
	}
	if analysis.IsIfChainTrivia(node) {
		return activeChainID, activeChain, nil
	}
	return 0, nil, nil
}

// verifyIfHead registers a p-if head node and verifies its ChainID is non-zero and
// unique.
//
// Takes node (*ast_domain.TemplateNode) which carries p-if.
// Takes ifDir (*ast_domain.Directive) which is node's p-if directive.
//
// Returns uint32 which identifies the active chain.
// Returns *observedIfChain which records the first branch.
// Returns error which reports a missing or duplicate chain ID.
func (state *treeVerifyState) verifyIfHead(
	node *ast_domain.TemplateNode,
	ifDir *ast_domain.Directive,
) (uint32, *observedIfChain, error) {
	if ifDir.ChainID == 0 {
		return 0, nil, fmt.Errorf("p-if on <%s> has zero ChainID: %w", node.TagName, ErrInvalidIfChain)
	}
	if _, exists := state.observedChains[ifDir.ChainID]; exists {
		return 0, nil, fmt.Errorf("duplicate ChainID %d on <%s>: %w", ifDir.ChainID, node.TagName, ErrInvalidIfChain)
	}
	chain := &observedIfChain{branches: 1, hasElse: false}
	state.observedChains[ifDir.ChainID] = chain
	return ifDir.ChainID, chain, nil
}

// verifyIfChainTable checks that unit.IfChains matches the chains observed in the AST
// when unit.IfChains is populated.
//
// Takes table (map[uint32]*midend_dto.IfChain) which is the TreeUnit's chain table.
//
// Returns error which wraps ErrInvalidIfChain on any discrepancy.
func (state *treeVerifyState) verifyIfChainTable(table map[uint32]*midend_dto.IfChain) error {
	if table == nil {
		return nil
	}
	if len(table) != len(state.observedChains) {
		return fmt.Errorf("IfChains has %d entries, AST has %d: %w", len(table), len(state.observedChains), ErrInvalidIfChain)
	}
	for chainID, observed := range state.observedChains {
		entry, ok := table[chainID]
		if !ok || entry == nil {
			return fmt.Errorf("missing ChainID %d in IfChains: %w", chainID, ErrInvalidIfChain)
		}
		if entry.ChainID != chainID {
			return fmt.Errorf("IfChain key %d has mismatched ChainID %d: %w", chainID, entry.ChainID, ErrInvalidIfChain)
		}
		if len(entry.Branches) != observed.branches || entry.HasElse != observed.hasElse {
			return fmt.Errorf(
				"IfChain %d branches/hasElse (%d/%v) differ from AST (%d/%v): %w",
				chainID,
				len(entry.Branches),
				entry.HasElse,
				observed.branches,
				observed.hasElse,
				ErrInvalidIfChain,
			)
		}
	}
	return nil
}

// CaptureTreeSnapshot hashes a frozen TemplateAST before compilation runs.
//
// Takes template (*ast_domain.TemplateAST) which is the frozen input tree.
//
// Returns *TreeSnapshot which holds the captured fingerprint and root pointers.
// Returns error which is non-nil when template nesting exceeds ast_domain.MaxCloneDepth.
func CaptureTreeSnapshot(template *ast_domain.TemplateAST) (*TreeSnapshot, error) {
	if template == nil {
		return &TreeSnapshot{
			rootPtrs:    nil,
			fingerprint: 0,
			nodeCount:   0,
			wasNil:      true,
		}, nil
	}
	hasher := fnv.New64a()
	count, err := hashTemplateAST(hasher, template)
	if err != nil {
		return nil, err
	}
	return &TreeSnapshot{
		rootPtrs:    slices.Clone(template.RootNodes),
		fingerprint: hasher.Sum64(),
		nodeCount:   count,
		wasNil:      false,
	}, nil
}

// VerifyTree checks structural invariants on a compiled TreeUnit: bounded nesting depth,
// non-nil nodes, valid p-if/p-else-if/p-else ChainID linkage, matching TreeUnit.IfChains
// and consistent TreeUnit.AttributePlans counts.
//
// Takes unit (*midend_dto.TreeUnit) which is the compiled tree unit to check.
//
// Returns error which describes the first violated invariant, or nil when valid.
func VerifyTree(unit *midend_dto.TreeUnit) error {
	if unit == nil {
		return ErrNilTreeUnit
	}
	if err := verifyAttributePlans(unit.AttributePlans); err != nil {
		return err
	}
	if unit.Template == nil {
		if len(unit.IfChains) > 0 {
			return fmt.Errorf("nil template has %d IfChains: %w", len(unit.IfChains), ErrInvalidIfChain)
		}
		return nil
	}
	state := &treeVerifyState{
		observedChains: make(map[uint32]*observedIfChain),
	}
	if err := state.verifySiblings(unit.Template.RootNodes, 0); err != nil {
		return err
	}
	return state.verifyIfChainTable(unit.IfChains)
}

// verifyContinuationBranch checks that a p-else-if or p-else branch attaches to an open
// p-if chain with a matching ChainID.
//
// Takes node (*ast_domain.TemplateNode) which carries the continuation branch.
// Takes directive (*ast_domain.Directive) which is the branch directive.
// Takes label (string) which names the directive in error messages.
// Takes activeChainID (uint32) which is the open chain's identifier.
// Takes activeChain (*observedIfChain) which is the open chain record.
//
// Returns error which wraps ErrInvalidIfChain when linkage fails.
func verifyContinuationBranch(
	node *ast_domain.TemplateNode,
	directive *ast_domain.Directive,
	label string,
	activeChainID uint32,
	activeChain *observedIfChain,
) error {
	if activeChainID == 0 || activeChain == nil || activeChain.hasElse {
		return fmt.Errorf("%s on <%s> has no open p-if chain: %w", label, node.TagName, ErrInvalidIfChain)
	}
	if directive.ChainID != activeChainID {
		return fmt.Errorf(
			"%s ChainID %d does not match active p-if ChainID %d: %w",
			label,
			directive.ChainID,
			activeChainID,
			ErrInvalidIfChain,
		)
	}
	return nil
}

// verifyAttributePlans verifies that every AttributePlan's slot counts match its Slots
// slice.
//
// Takes plans (map[*ast_domain.TemplateNode]*midend_dto.AttributePlan) which holds cached
// attribute plans.
//
// Returns error which wraps ErrInvalidAttributePlan on any mismatch.
func verifyAttributePlans(plans map[*ast_domain.TemplateNode]*midend_dto.AttributePlan) error {
	for node, plan := range plans {
		if plan == nil {
			return fmt.Errorf("nil AttributePlan for node %p: %w", node, ErrInvalidAttributePlan)
		}
		var staticCount, runtimeCount, writerCount int
		for _, slot := range plan.Slots {
			switch slot.Kind {
			case midend_dto.AttributeSlotStatic:
				staticCount++
			case midend_dto.AttributeSlotRuntime:
				runtimeCount++
			case midend_dto.AttributeSlotWriter:
				writerCount++
			default:
				return fmt.Errorf("unknown AttributeSlotKind %d: %w", slot.Kind, ErrInvalidAttributePlan)
			}
		}
		if staticCount != plan.StaticCount || runtimeCount != plan.RuntimeCount || writerCount != plan.WriterCount {
			return fmt.Errorf(
				"plan counts (%d/%d/%d) do not match slots (%d/%d/%d): %w",
				plan.StaticCount,
				plan.RuntimeCount,
				plan.WriterCount,
				staticCount,
				runtimeCount,
				writerCount,
				ErrInvalidAttributePlan,
			)
		}
	}
	return nil
}

// hashTemplateAST feeds every structural and semantic field of template into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes template (*ast_domain.TemplateAST) which is the tree to hash.
//
// Returns int which counts visited nodes.
// Returns error which is non-nil when nesting exceeds ast_domain.MaxCloneDepth.
func hashTemplateAST(hasher hash.Hash64, template *ast_domain.TemplateAST) (int, error) {
	writeUint64(hasher, uint64(len(template.RootNodes)))
	count := 0
	for _, root := range template.RootNodes {
		subCount, err := hashTemplateNode(hasher, root, 0)
		if err != nil {
			return 0, err
		}
		count += subCount
	}
	return count, nil
}

// hashTemplateNode hashes one node and its descendants up to MaxCloneDepth.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes node (*ast_domain.TemplateNode) which is the node to hash.
// Takes depth (int) which is the current recursion depth.
//
// Returns int which counts visited nodes in this subtree.
// Returns error which is non-nil when depth exceeds ast_domain.MaxCloneDepth.
func hashTemplateNode(hasher hash.Hash64, node *ast_domain.TemplateNode, depth int) (int, error) {
	if depth > ast_domain.MaxCloneDepth {
		return 0, fmt.Errorf("snapshotting tree %d deep: %w", depth, ast_domain.ErrCloneDepthExceeded)
	}
	if node == nil {
		writeByte(hasher, hashNilMarker)
		return 0, nil
	}
	writeInt(hasher, int(node.NodeType))
	writeString(hasher, node.TagName)
	writeString(hasher, node.TextContent)
	writeBool(hasher, node.IsHoisted)
	writeBytes(hasher, node.PrerenderedHTML)
	hashExpression(hasher, node.Key)
	hashAttributes(hasher, node.Attributes)
	hashDynamicAttributes(hasher, node.DynamicAttributes())
	hashDirectives(hasher, node)
	hashAnnotation(hasher, node.GoAnnotations)

	writeUint64(hasher, uint64(len(node.Children)))
	count := 1
	for _, child := range node.Children {
		subCount, err := hashTemplateNode(hasher, child, depth+1)
		if err != nil {
			return 0, err
		}
		count += subCount
	}
	return count, nil
}

// hashAttributes writes static HTML attributes into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes attributes ([]ast_domain.HTMLAttribute) which are the attributes.
func hashAttributes(hasher hash.Hash64, attributes []ast_domain.HTMLAttribute) {
	writeUint64(hasher, uint64(len(attributes)))
	for index := range attributes {
		writeString(hasher, attributes[index].Name)
		writeString(hasher, attributes[index].Value)
	}
}

// hashDynamicAttributes writes dynamic attributes into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes attributes ([]ast_domain.DynamicAttribute) which are dynamic attrs.
func hashDynamicAttributes(hasher hash.Hash64, attributes []ast_domain.DynamicAttribute) {
	writeUint64(hasher, uint64(len(attributes)))
	for index := range attributes {
		writeString(hasher, attributes[index].Name)
		hashExpression(hasher, attributes[index].Expression)
	}
}

// hashDirectives writes core directives and event maps on node into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes node (*ast_domain.TemplateNode) which carries the directives.
func hashDirectives(hasher hash.Hash64, node *ast_domain.TemplateNode) {
	for directiveType := ast_domain.DirectiveIf; directiveType <= ast_domain.DirectiveTimeline; directiveType++ {
		directive := node.GetDirective(directiveType)
		if directive == nil {
			continue
		}
		writeUint64(hasher, uint64(directiveType))
		hashDirective(hasher, directive)
	}
	writeByte(hasher, hashFieldSeparator)
	hashEventMap(hasher, node.OnEvents())
	hashEventMap(hasher, node.CustomEvents())
}

// hashEventMap writes a sorted event directive map into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes events (map[string][]ast_domain.Directive) which holds event handlers.
func hashEventMap(hasher hash.Hash64, events map[string][]ast_domain.Directive) {
	writeUint64(hasher, uint64(len(events)))
	for _, eventName := range slices.Sorted(maps.Keys(events)) {
		writeString(hasher, eventName)
		handlers := events[eventName]
		writeUint64(hasher, uint64(len(handlers)))
		for index := range handlers {
			hashDirective(hasher, &handlers[index])
		}
	}
}

// hashDirective writes one directive's key fields into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes directive (*ast_domain.Directive) which is the directive to hash.
func hashDirective(hasher hash.Hash64, directive *ast_domain.Directive) {
	writeUint64(hasher, uint64(directive.ChainID))
	writeString(hasher, directive.Arg)
	writeString(hasher, directive.Modifier)
	writeString(hasher, directive.RawExpression)
	writeBool(hasher, directive.IsStaticEvent)
	hashExpression(hasher, directive.Expression)
	hashExpression(hasher, directive.ChainKey)
}

// hashAnnotation writes mutable annotation fields into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes annotation (*ast_domain.GoGeneratorAnnotation) which may be nil.
func hashAnnotation(hasher hash.Hash64, annotation *ast_domain.GoGeneratorAnnotation) {
	if annotation == nil {
		writeByte(hasher, hashNilMarker)
		return
	}
	writeBool(hasher, annotation.IsStatic)
	writeBool(hasher, annotation.IsStructurallyStatic)
	writeBool(hasher, annotation.IsFullyPrerenderable)
	hashExpression(hasher, annotation.EffectiveKeyExpression)
	if annotation.OriginalPackageAlias != nil {
		writeString(hasher, *annotation.OriginalPackageAlias)
	} else {
		writeByte(hasher, hashNilMarker)
	}
}

// hashExpression writes an expression's string representation into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes expression (ast_domain.Expression) which may be nil.
func hashExpression(hasher hash.Hash64, expression ast_domain.Expression) {
	if expression == nil {
		writeByte(hasher, hashNilMarker)
		return
	}
	writeString(hasher, expression.String())
}

// writeString writes a length-prefixed string into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes text (string) which is the string to hash.
func writeString(hasher hash.Hash64, text string) {
	writeUint64(hasher, uint64(len(text)))
	_, _ = hasher.Write([]byte(text))
	writeByte(hasher, hashFieldSeparator)
}

// writeBytes writes a length-prefixed byte slice into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes data ([]byte) which is the slice to hash.
func writeBytes(hasher hash.Hash64, data []byte) {
	if data == nil {
		writeByte(hasher, hashNilMarker)
		return
	}
	writeUint64(hasher, uint64(len(data)))
	_, _ = hasher.Write(data)
	writeByte(hasher, hashFieldSeparator)
}

// writeBool writes a single boolean marker byte into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes flag (bool) which is the boolean to hash.
func writeBool(hasher hash.Hash64, flag bool) {
	if flag {
		writeByte(hasher, 1)
		return
	}
	writeByte(hasher, 0)
}

// writeInt encodes a signed integer into hasher without signed-to-unsigned casts.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes value (int) which is the signed integer to hash.
func writeInt(hasher hash.Hash64, value int) {
	var buffer [24]byte
	encoded := strconv.AppendInt(buffer[:0], int64(value), decimalBase)
	_, _ = hasher.Write(encoded)
	writeByte(hasher, hashFieldSeparator)
}

// writeUint64 writes a little-endian uint64 into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes value (uint64) which is the integer to hash.
func writeUint64(hasher hash.Hash64, value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	_, _ = hasher.Write(encoded[:])
}

// writeByte writes one byte into hasher.
//
// Takes hasher (hash.Hash64) which receives encoded bytes.
// Takes value (byte) which is the byte to hash.
func writeByte(hasher hash.Hash64, value byte) {
	_, _ = hasher.Write([]byte{value})
}
