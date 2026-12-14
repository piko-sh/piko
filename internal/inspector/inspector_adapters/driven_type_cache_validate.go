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

package inspector_adapters

import (
	"bytes"
	"errors"
	"fmt"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/inspector/inspector_domain"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
)

var (
	// errInvalidTypeDataView reports a verified frame whose packages break the inspector's
	// semantic rules.
	errInvalidTypeDataView = errors.New("type data failed semantic validation")
)

// viewRuleBroken identifies the first semantic rule a package encoding violates.
type viewRuleBroken struct {
	// packagePath is the import path of the package breaking the rule.
	packagePath string

	// rule describes the rule.
	rule string
}

// validateTypeDataView checks verified packages against the rules in
// inspector_domain.ValidateTypeData.
//
// Only the first failure is reported. Decoding restores missing maps as empty maps.
//
// Takes view (*type_data_pwk.TypeDataView) which is the verified frame.
//
// Returns error which wraps errInvalidTypeDataView and names the package and rule, or nil
// when every package is valid.
func validateTypeDataView(view *type_data_pwk.TypeDataView) error {
	for index := range view.PackagesLen() {
		broken, ok := validatePackageView(view.PackagesKeyBytesAt(index), view.PackagesValueAt(index))
		if !ok {
			return fmt.Errorf("%w: package %q: %s", errInvalidTypeDataView, broken.packagePath, broken.rule)
		}
	}
	return nil
}

// validatePackageView checks one package, its named types and its functions.
//
// Takes key ([]byte) which is the import path the frame's package map files it under.
// Takes view (type_data_pwk.PackageView) which is the package's record.
//
// Returns viewRuleBroken which names the broken rule when ok is false.
// Returns bool which is true when the package is valid.
func validatePackageView(key []byte, view type_data_pwk.PackageView) (viewRuleBroken, bool) {
	packagePath := wire.BytesToStringPinned(key)
	path := view.PathBytes()
	if len(path) == 0 || string(path) != packagePath {
		return viewRuleBroken{packagePath: packagePath, rule: "has an incorrect or empty Path"}, false
	}
	if len(view.NameBytes()) == 0 {
		return viewRuleBroken{packagePath: packagePath, rule: "has an empty Name"}, false
	}
	for index := range view.NamedTypesLen() {
		if rule, ok := validateTypeView(packagePath, view.NamedTypesKeyBytesAt(index), view.NamedTypesValueAt(index)); !ok {
			return viewRuleBroken{packagePath: packagePath, rule: rule}, false
		}
	}
	for index := range view.FunctionsLen() {
		name := view.FunctionsValueAt(index).NameBytes()
		if len(name) == 0 || !bytes.Equal(name, view.FunctionsKeyBytesAt(index)) {
			return viewRuleBroken{packagePath: packagePath, rule: "has a function with an incorrect or empty Name"}, false
		}
	}
	return viewRuleBroken{}, true
}

// validateTypeView checks a named type, its fields and its methods.
//
// Takes packagePath (string) which is the owning package's import path.
// Takes key ([]byte) which is the name the package's type map files the type under.
// Takes view (type_data_pwk.TypeView) which is the type's record.
//
// Returns string which describes the broken rule when ok is false.
// Returns bool which is true when the type is valid.
func validateTypeView(packagePath string, key []byte, view type_data_pwk.TypeView) (string, bool) {
	name := view.NameBytes()
	switch {
	case len(name) == 0 || !bytes.Equal(name, key):
		return "has a type with an incorrect or empty Name", false
	case len(view.DefinedInFilePathBytes()) == 0:
		return "has a type with an empty DefinedInFilePath", false
	case len(view.TypeStringBytes()) == 0:
		return "has a type with an empty TypeString", false
	case len(view.UnderlyingTypeStringBytes()) == 0:
		return "has a type with an empty UnderlyingTypeString", false
	}
	for index := range view.FieldsLen() {
		if rule, ok := validateFieldView(packagePath, name, view.FieldsAt(index)); !ok {
			return rule, false
		}
	}
	for index := range view.MethodsLen() {
		method := view.MethodsAt(index)
		if len(method.NameBytes()) == 0 || len(method.DeclaringPackagePathBytes()) == 0 || len(method.DeclaringTypeNameBytes()) == 0 {
			return "has a method with an empty Name, DeclaringPackagePath or DeclaringTypeName", false
		}
	}
	return "", true
}

// validateFieldView checks one struct field and its composite parts.
//
// Takes packagePath (string) which is the owning package's import path.
// Takes typeName ([]byte) which is the owning type's name.
// Takes view (type_data_pwk.FieldView) which is the field's record.
//
// Returns string which describes the broken rule when ok is false.
// Returns bool which is true when the field is valid.
func validateFieldView(packagePath string, typeName []byte, view type_data_pwk.FieldView) (string, bool) {
	switch {
	case len(view.NameBytes()) == 0 || len(view.TypeStringBytes()) == 0 || len(view.UnderlyingTypeStringBytes()) == 0:
		return "has a field with an empty Name, TypeString or UnderlyingTypeString", false
	case string(view.DeclaringPackagePathBytes()) != packagePath:
		return "has a field whose DeclaringPackagePath is not its package", false
	case len(typeName) == 0 || !bytes.Equal(view.DeclaringTypeNameBytes(), typeName):
		return "has a field whose DeclaringTypeName is not its type", false
	case view.IsUnderlyingPrimitive() && !view.IsUnderlyingInternalType():
		return "has a field marked underlying primitive but not underlying internal", false
	}
	partCount := view.CompositePartsLen()
	compositeType := view.CompositeType()
	if partCount > 0 && compositeType == type_data_pwk.CompositeTypeNone {
		return "has a field with composite parts but no CompositeType", false
	}
	if partCount == 0 && compositeType != type_data_pwk.CompositeTypeNone && compositeType != type_data_pwk.CompositeTypeSignature {
		return "has a composite field without CompositeParts", false
	}
	hasGenericPlaceholderPart := false
	for index := range partCount {
		partHasGeneric, rule, ok := validatePartView(view.CompositePartsAt(index))
		if !ok {
			return rule, false
		}
		hasGenericPlaceholderPart = hasGenericPlaceholderPart || partHasGeneric
	}
	facts := inspector_domain.PackagePathFacts{
		PackagePath:               view.PackagePathPinned(),
		TypeString:                view.TypeStringPinned(),
		HasGenericPlaceholderPart: hasGenericPlaceholderPart,
		IsUnderlyingPrimitive:     view.IsUnderlyingPrimitive(),
		IsInternalType:            view.IsInternalType(),
		IsGenericPlaceholder:      view.IsGenericPlaceholder(),
		IsAlias:                   view.IsAlias(),
	}
	if !inspector_domain.PackagePathConsistent(facts) {
		return "has a field whose PackagePath disagrees with its TypeString", false
	}
	return "", true
}

// validatePartView checks one composite part and, when it is itself composite, its nested
// parts in a single bottom-up pass.
//
// Takes view (type_data_pwk.CompositePartView) which is the part's record.
//
// Returns bool which is true when this part or any nested part is a generic placeholder.
// Returns string which describes the broken rule when ok is false.
// Returns bool which is true when the part is valid.
func validatePartView(view type_data_pwk.CompositePartView) (bool, string, bool) {
	switch {
	case len(view.RoleBytes()) == 0 || len(view.TypeStringBytes()) == 0 || len(view.UnderlyingTypeStringBytes()) == 0:
		return false, "has a composite part with an empty Role, TypeString or UnderlyingTypeString", false
	case view.IsUnderlyingPrimitive() && !view.IsUnderlyingInternalType():
		return false, "has a composite part marked underlying primitive but not underlying internal", false
	}
	hasGenericPlaceholderPart, rule, ok := validateNestedPartViews(view)
	if !ok {
		return false, rule, false
	}
	facts := inspector_domain.PackagePathFacts{
		PackagePath:               view.PackagePathPinned(),
		TypeString:                view.TypeStringPinned(),
		HasGenericPlaceholderPart: hasGenericPlaceholderPart,
		IsUnderlyingPrimitive:     view.IsUnderlyingPrimitive(),
		IsInternalType:            view.IsInternalType(),
		IsGenericPlaceholder:      view.IsGenericPlaceholder(),
		IsAlias:                   view.IsAlias(),
	}
	if !inspector_domain.PackagePathConsistent(facts) {
		return false, "has a composite part whose PackagePath disagrees with its TypeString", false
	}
	return view.IsGenericPlaceholder() || hasGenericPlaceholderPart, "", true
}

// validateNestedPartViews checks the nested parts of a composite part in one bottom-up
// pass and reports whether any descendant is a generic placeholder.
//
// Takes view (type_data_pwk.CompositePartView) which is the parent part's record.
//
// Returns bool which is true when any nested part is a generic placeholder.
// Returns string which describes the broken rule when ok is false.
// Returns bool which is true when the nested parts are valid.
func validateNestedPartViews(view type_data_pwk.CompositePartView) (bool, string, bool) {
	partCount := view.CompositePartsLen()
	compositeType := view.CompositeType()
	if compositeType == type_data_pwk.CompositeTypeNone {
		return partCount > 0 && nestedPartIsGenericPlaceholder(view), "", true
	}
	if partCount == 0 {
		if compositeType != type_data_pwk.CompositeTypeSignature {
			return false, "has a composite part without CompositeParts", false
		}
		return false, "", true
	}
	hasGeneric := false
	for index := range partCount {
		childHasGeneric, rule, ok := validatePartView(view.CompositePartsAt(index))
		if !ok {
			return false, rule, false
		}
		hasGeneric = hasGeneric || childHasGeneric
	}
	return hasGeneric, "", true
}

// nestedPartIsGenericPlaceholder reports whether any of a part's nested parts, at any
// depth, is a generic placeholder. It is only reached for non-composite parts that still
// carry nested part records.
//
// Takes view (type_data_pwk.CompositePartView) which is the part's record.
//
// Returns bool which is true when a generic placeholder is found.
func nestedPartIsGenericPlaceholder(view type_data_pwk.CompositePartView) bool {
	for index := range view.CompositePartsLen() {
		child := view.CompositePartsAt(index)
		if child.IsGenericPlaceholder() || nestedPartIsGenericPlaceholder(child) {
			return true
		}
	}
	return false
}
