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
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/typefacts"
	"piko.sh/piko/internal/typefacts/tstype"
)

const (
	// pointerPrefix is the symbol used to mark pointer types in Go type strings.
	pointerPrefix = "*"

	// slicePrefix is the marker for slice types in Go type strings.
	slicePrefix = "[]"

	// actionCallMethodName is the method an action struct handles its requests with.
	actionCallMethodName = "Call"

	// maxActionTypeArgumentDepth caps how deeply generic type arguments nest before the
	// innermost instantiations are left unresolved.
	maxActionTypeArgumentDepth = 32
)

// ResolveActionTypes resolves action inputs, outputs and capabilities in place.
//
// Takes manifest (*annotator_dto.ActionManifest) which holds the discovered actions.
// Takes typeResolver (*TypeResolver) which provides access to their Go packages.
//
// Returns []*ast_domain.Diagnostic which lists resolution problems, or nil when
// there are no actions or problems.
func ResolveActionTypes(
	ctx context.Context,
	manifest *annotator_dto.ActionManifest,
	typeResolver *TypeResolver,
) []*ast_domain.Diagnostic {
	if manifest == nil || len(manifest.Actions) == 0 {
		return nil
	}

	ctx, l := logger_domain.From(ctx, log)
	var diagnostics []*ast_domain.Diagnostic

	l.Internal(ctx, "Resolving action types",
		logger_domain.Int("actionCount", len(manifest.Actions)),
	)

	packages := PackageLookup(typeResolver.inspector)

	for i := range manifest.Actions {
		action := &manifest.Actions[i]
		actionDiags := resolveActionDefinition(ctx, action, packages, manifest.HTTPMethodOverrides)
		diagnostics = append(diagnostics, actionDiags...)

		manifest.ByName[action.Name] = action
	}

	l.Internal(ctx, "Action type resolution complete",
		logger_domain.Int("diagnosticCount", len(diagnostics)),
	)

	return diagnostics
}

// resolveActionDefinition enriches a single action with type information.
//
// Takes action (*annotator_dto.ActionDefinition) which is the action to enrich with type
// details.
// Takes packages (PackageLookup) which finds packages by import path for type lookups.
// Takes overrides (map[string]annotator_dto.HTTPMethodOverride) which holds every
// Method() receiver found in the actions directory.
//
// Returns []*ast_domain.Diagnostic which contains any errors found during resolution.
func resolveActionDefinition(
	ctx context.Context,
	action *annotator_dto.ActionDefinition,
	packages PackageLookup,
	overrides map[string]annotator_dto.HTTPMethodOverride,
) []*ast_domain.Diagnostic {
	ctx, l := logger_domain.From(ctx, log)
	pkg, diagnostic := findActionPackage(ctx, action, packages)
	if pkg == nil {
		if diagnostic != nil {
			return []*ast_domain.Diagnostic{diagnostic}
		}
		return nil
	}

	actionType, diagnostic := findActionStructType(action, pkg)
	if actionType == nil {
		return []*ast_domain.Diagnostic{diagnostic}
	}

	var diagnostics []*ast_domain.Diagnostic
	if promoted := applyPromotedHTTPMethodOverride(action, actionType, overrides); promoted != nil {
		diagnostics = append(diagnostics, promoted)
	}

	callMethod, diagnostic := findActionCallMethod(action, actionType)
	if callMethod == nil {
		return append(diagnostics, diagnostic)
	}

	extractInputOutputTypes(ctx, action, callMethod, packages)
	action.Capabilities = detectActionCapabilities(actionType)

	l.Trace(ctx, "Resolved action type",
		logger_domain.String("action", action.Name),
		logger_domain.String("struct", action.StructName),
		logger_domain.Int("paramCount", len(action.CallParams)),
		logger_domain.Bool("hasOutput", action.OutputType != nil),
	)

	return diagnostics
}

// findActionPackage finds the package containing an action.
//
// Takes action (*annotator_dto.ActionDefinition) which specifies the action to find.
// Takes packages (PackageLookup) which finds packages by import path.
//
// Returns *inspector_dto.Package which is the package containing the action, or nil if
// not found.
// Returns *ast_domain.Diagnostic which is always nil.
func findActionPackage(
	ctx context.Context,
	action *annotator_dto.ActionDefinition,
	packages PackageLookup,
) (*inspector_dto.Package, *ast_domain.Diagnostic) {
	ctx, l := logger_domain.From(ctx, log)
	pkg, ok := packages.LookupPackage(ctx, action.PackagePath)
	if !ok {
		l.Internal(ctx, "Package not found for action",
			logger_domain.String("action", action.Name),
			logger_domain.String("packagePath", action.PackagePath),
		)
		return nil, nil
	}
	return pkg, nil
}

// findActionStructType finds the struct type for an action.
//
// Takes action (*annotator_dto.ActionDefinition) which defines the action to look up.
// Takes pkg (*inspector_dto.Package) which contains the package's named types.
//
// Returns *inspector_dto.Type which is the found struct type, or nil if not found.
// Returns *ast_domain.Diagnostic which reports an error when the action struct type does
// not exist in the package.
func findActionStructType(
	action *annotator_dto.ActionDefinition,
	pkg *inspector_dto.Package,
) (*inspector_dto.Type, *ast_domain.Diagnostic) {
	actionType, ok := pkg.NamedTypes[action.StructName]
	if !ok {
		return nil, ast_domain.NewDiagnosticWithCode(
			ast_domain.Error,
			"Action struct type not found: "+action.StructName,
			action.FilePath,
			annotator_dto.CodeActionError,
			ast_domain.Location{},
			"",
		)
	}
	return actionType, nil
}

// findActionCallMethod finds the Call method on an action struct.
//
// Takes action (*annotator_dto.ActionDefinition) which specifies the action to find the
// method for.
// Takes actionType (*inspector_dto.Type) which provides the type to search.
//
// Returns *inspector_dto.Method which is the found Call method, or nil if not found.
// Returns *ast_domain.Diagnostic which contains an error when the action struct has no
// Call method.
func findActionCallMethod(
	action *annotator_dto.ActionDefinition,
	actionType *inspector_dto.Type,
) (*inspector_dto.Method, *ast_domain.Diagnostic) {
	callMethod := findMethodInType(actionType, actionCallMethodName)
	if callMethod == nil {
		return nil, ast_domain.NewDiagnosticWithCode(
			ast_domain.Error,
			"Action struct '"+action.StructName+"' has no Call method",
			action.FilePath,
			annotator_dto.CodeActionError,
			ast_domain.Location{},
			"",
		)
	}
	return callMethod, nil
}

// extractInputOutputTypes extracts input and output types from a Call method.
//
// Takes action (*annotator_dto.ActionDefinition) which receives the extracted type
// information.
// Takes callMethod (*inspector_dto.Method) which provides the method signature to
// analyse.
// Takes packages (PackageLookup) which provides package definitions for type resolution.
func extractInputOutputTypes(
	ctx context.Context,
	action *annotator_dto.ActionDefinition,
	callMethod *inspector_dto.Method,
	packages PackageLookup,
) {
	for i, paramTypeString := range callMethod.Signature.Params {
		typeInfo := extractTypeInfoFromString(ctx, paramTypeString, canonicalAt(callMethod.Signature.CanonicalParams, i), packages)
		if typeInfo != nil {
			if i < len(callMethod.Signature.ParamNames) {
				typeInfo.ParamName = callMethod.Signature.ParamNames[i]
			}
			action.CallParams = append(action.CallParams, *typeInfo)
		}
	}

	if len(callMethod.Signature.Results) > 0 {
		firstResult := callMethod.Signature.Results[0]
		if !isErrorTypeString(firstResult) {
			action.OutputType = extractTypeInfoFromString(ctx, firstResult, canonicalAt(callMethod.Signature.CanonicalResults, 0), packages)
			action.HasError = len(callMethod.Signature.Results) > 1
		} else {
			action.HasError = true
		}
	}
}

// findMethodInType finds a method in a type's method set by name, which includes the
// methods the type gains from embedded types.
//
// Takes t (*inspector_dto.Type) which is the type to search.
// Takes methodName (string) which is the name of the method to find.
//
// Returns *inspector_dto.Method which is the method, or nil when the type has none by
// that name.
func findMethodInType(t *inspector_dto.Type, methodName string) *inspector_dto.Method {
	for _, method := range t.Methods {
		if method.Name == methodName {
			return method
		}
	}
	return nil
}

// isErrorTypeString checks if a type string represents the error type.
//
// Takes typeString (string) which is the type name to check.
//
// Returns bool which is true if the type string equals "error".
func isErrorTypeString(typeString string) bool {
	return typeString == "error"
}

// extractTypeInfoFromString derives action type information from a Go type string.
//
// When a canonical name is available, the TypeScript mapping uses it so import aliases do
// not affect the wire type.
//
// Takes typeString (string) which is the Go type representation to parse.
// Takes canonicalTypeString (string) which is the same type with every package qualified
// by its full import path, or empty when unknown.
// Takes packages (PackageLookup) which provides package data for resolving qualified
// types.
//
// Returns *annotator_dto.ActionTypeInfo which contains the parsed type details including
// name, TypeScript equivalent, and any resolved fields.
func extractTypeInfoFromString(
	ctx context.Context,
	typeString string,
	canonicalTypeString string,
	packages PackageLookup,
) *annotator_dto.ActionTypeInfo {
	return extractTypeInfoAtDepth(ctx, typeString, canonicalTypeString, packages, 0)
}

// extractTypeInfoAtDepth derives action type information from a Go type string, tracking
// how deeply generic type arguments have nested.
//
// Takes typeString (string) which is the Go type representation to parse.
// Takes canonicalTypeString (string) which is the canonical form, or empty when unknown.
// Takes packages (PackageLookup) which provides package data.
// Takes depth (int) which is how many generic argument levels have been entered.
//
// Returns *annotator_dto.ActionTypeInfo which contains the parsed type details.
func extractTypeInfoAtDepth(
	ctx context.Context,
	typeString string,
	canonicalTypeString string,
	packages PackageLookup,
	depth int,
) *annotator_dto.ActionTypeInfo {
	mappedTypeString := typeString
	if canonicalTypeString != "" {
		mappedTypeString = canonicalTypeString
	}
	typeInfo := &annotator_dto.ActionTypeInfo{
		Name:          typeString,
		TSType:        tstype.OfTypeString(strings.TrimPrefix(mappedTypeString, pointerPrefix), tstype.ModeWire),
		IsPointer:     strings.HasPrefix(typeString, pointerPrefix),
		Description:   "",
		ParamName:     "",
		PackagePath:   "",
		PackageName:   "",
		Fields:        nil,
		TypeParams:    nil,
		Generic:       nil,
		TypeArguments: nil,
	}

	cleanTypeString := strings.TrimPrefix(typeString, pointerPrefix)

	if head, arguments, generic := tstype.SplitTypeArguments(cleanTypeString); generic {
		if depth < maxActionTypeArgumentDepth {
			resolveGenericActionType(ctx, typeInfo, head, arguments, strings.TrimPrefix(canonicalTypeString, pointerPrefix), packages, depth)
		}
	} else if packageAlias, typeName, found := strings.CutLast(cleanTypeString, "."); found {
		resolveQualifiedActionType(ctx, typeInfo, packageAlias, typeName, packages)
	} else if typefacts.IsPredeclared(cleanTypeString) {
		typeInfo.Name = cleanTypeString
	}

	return typeInfo
}

// resolveQualifiedActionType fills in a package-qualified, non-generic type, leaving
// typeInfo unchanged when the package cannot be found.
//
// Takes typeInfo (*annotator_dto.ActionTypeInfo) which receives the resolved details.
// Takes packageAlias (string) which is the package qualifier as written.
// Takes typeName (string) which is the unqualified type name.
// Takes packages (PackageLookup) which provides package data.
func resolveQualifiedActionType(ctx context.Context, typeInfo *annotator_dto.ActionTypeInfo, packageAlias, typeName string, packages PackageLookup) {
	packagePath := findActionTypePackagePath(packages, packageAlias, typeName)
	if packagePath == "" {
		return
	}
	pkg, ok := packages.LookupPackage(ctx, packagePath)
	if !ok {
		return
	}
	typeInfo.Name = typeName
	typeInfo.PackagePath = packagePath
	typeInfo.PackageName = pkg.Name
	typeInfo.Fields = extractFieldsFromType(ctx, pkg.NamedTypes[typeName], packages)
}

// resolveGenericActionType resolves a generic type and its arguments for an action.
//
// Fields retain the generic type's parameters. Generated Go code keeps the original
// spelling of the instantiation. An unknown type or a mismatch in argument count leaves
// the instantiation unchanged.
//
// Takes typeInfo (*annotator_dto.ActionTypeInfo) which receives the resolved details.
// Takes head (string) which is the qualified generic type name, such as "dto.Page".
// Takes arguments ([]string) which are the written type arguments.
// Takes canonicalTypeString (string) which is the canonical instantiation, or empty.
// Takes packages (PackageLookup) which provides package data.
// Takes depth (int) which is how many generic argument levels have been entered.
func resolveGenericActionType(
	ctx context.Context,
	typeInfo *annotator_dto.ActionTypeInfo,
	head string,
	arguments []string,
	canonicalTypeString string,
	packages PackageLookup,
	depth int,
) {
	packageAlias, typeName, found := strings.CutLast(head, ".")
	if !found {
		return
	}
	packagePath := findActionTypePackagePath(packages, packageAlias, typeName)
	if packagePath == "" {
		return
	}
	pkg, ok := packages.LookupPackage(ctx, packagePath)
	if !ok {
		return
	}
	definition := pkg.NamedTypes[typeName]
	if len(definition.TypeParams) != len(arguments) {
		return
	}

	_, canonicalArguments, canonicalGeneric := tstype.SplitTypeArguments(canonicalTypeString)
	if !canonicalGeneric || len(canonicalArguments) != len(arguments) {
		canonicalArguments = nil
	}

	typeInfo.Generic = &annotator_dto.ActionTypeInfo{
		Name:          typeName,
		ParamName:     "",
		PackagePath:   packagePath,
		PackageName:   pkg.Name,
		TSType:        "",
		Description:   "",
		Fields:        extractFieldsFromType(ctx, definition, packages),
		TypeParams:    slices.Clone(definition.TypeParams),
		Generic:       nil,
		TypeArguments: nil,
		IsPointer:     false,
	}
	typeInfo.TypeArguments = make([]annotator_dto.ActionTypeInfo, len(arguments))
	for index, argument := range arguments {
		typeInfo.TypeArguments[index] = *extractTypeInfoAtDepth(ctx, argument, canonicalAt(canonicalArguments, index), packages, depth+1)
	}
}

// canonicalAt returns the canonical type string at an index of a signature's canonical
// list.
//
// Takes canonicalTypeStrings ([]string) which may be shorter than the written list, or
// nil when the signature was captured without canonical forms.
// Takes index (int) which is the parameter or result position.
//
// Returns string which is the canonical type, or empty when there is none.
func canonicalAt(canonicalTypeStrings []string, index int) string {
	if index < len(canonicalTypeStrings) {
		return canonicalTypeStrings[index]
	}
	return ""
}

// findActionTypePackagePath finds a package declaring the qualified action type.
//
// Package names take precedence over import path suffixes. The smallest import path
// breaks ties.
//
// Takes packages (PackageLookup) which finds the loaded packages declaring a type.
// Takes packageAlias (string) which is the qualifier used in the type string.
// Takes typeName (string) which is the type the package must declare.
//
// Returns string which is the chosen import path, or empty when none matches.
func findActionTypePackagePath(packages PackageLookup, packageAlias, typeName string) string {
	var found string
	foundByName := false
	for packagePath, packageName := range packages.PackagesDeclaringType(typeName) {
		byName := packageName == packageAlias
		if !byName && !strings.HasSuffix(packagePath, "/"+packageAlias) {
			continue
		}
		if found == "" || (byName && !foundByName) || (byName == foundByName && packagePath < found) {
			found = packagePath
			foundByName = byName
		}
	}
	return found
}

// extractFieldsFromType extracts field information from a struct type.
//
// Takes t (*inspector_dto.Type) which is the struct type to extract fields from.
// Takes packages (PackageLookup) which provides type definitions for resolving nested
// types.
//
// Returns []annotator_dto.ActionFieldInfo which contains the extracted field metadata
// including JSON names, validation rules, and nested type information.
func extractFieldsFromType(
	ctx context.Context,
	t *inspector_dto.Type,
	packages PackageLookup,
) []annotator_dto.ActionFieldInfo {
	fields := make([]annotator_dto.ActionFieldInfo, 0, len(t.Fields))

	for _, field := range t.Fields {
		fieldInfo := annotator_dto.ActionFieldInfo{
			Name:         field.Name,
			GoType:       field.TypeString,
			TSType:       tstype.Of(field, tstype.ModeWire),
			JSONName:     resolveFieldJSONName(field.RawTag, field.Name),
			Validation:   extractValidateTag(field.RawTag),
			Optional:     isOptionalField(field),
			IsFileUpload: isFileUploadType(field.TypeString, field.PackagePath),
			IsPointer:    strings.HasPrefix(field.TypeString, pointerPrefix),
			NestedType:   nil,
			Description:  "",
		}

		if !fieldInfo.IsFileUpload && !field.IsInternalType && field.PackagePath != "" {
			nestedTypeName := extractTypeName(field.TypeString)
			if pkg, ok := packages.LookupPackage(ctx, field.PackagePath); ok {
				if nestedType, ok := pkg.NamedTypes[nestedTypeName]; ok {
					fieldInfo.NestedType = &annotator_dto.ActionTypeInfo{
						Name:          nestedType.Name,
						PackagePath:   field.PackagePath,
						PackageName:   pkg.Name,
						Fields:        extractFieldsFromType(ctx, nestedType, packages),
						ParamName:     "",
						TSType:        "",
						Description:   "",
						TypeParams:    nil,
						Generic:       nil,
						TypeArguments: nil,
						IsPointer:     false,
					}
				}
			}
		}

		fields = append(fields, fieldInfo)
	}

	return fields
}

// extractTypeName extracts the type name from a type string, removing pointer prefixes,
// package prefixes, and slice/map wrappers.
//
// Takes typeString (string) which is the full type representation to parse.
//
// Returns string which is the simple type name without qualifiers.
func extractTypeName(typeString string) string {
	typeString = strings.TrimPrefix(typeString, pointerPrefix)

	typeString = strings.TrimPrefix(typeString, slicePrefix)

	if _, typeName, found := strings.CutLast(typeString, "."); found {
		return typeName
	}

	return typeString
}

// detectActionCapabilities detects which capability interfaces an action implements by
// examining its method set.
//
// Takes t (*inspector_dto.Type) which is the type to inspect for capability methods.
//
// Returns annotator_dto.ActionCapabilities which contains flags for each detected
// capability.
func detectActionCapabilities(t *inspector_dto.Type) annotator_dto.ActionCapabilities {
	caps := annotator_dto.ActionCapabilities{}

	for _, method := range t.Methods {
		switch method.Name {
		case "StreamProgress":
			caps.HasSSE = true
		case "SSEGetAlias":
			caps.SSEGetAlias = true
		case "Middlewares":
			caps.HasMiddlewares = true
		case "RateLimit":
			caps.HasRateLimit = true
		case "ResourceLimits":
			caps.HasResourceLimits = true
		case "CacheConfig":
			caps.HasCacheConfig = true
		}
	}

	return caps
}

// extractJSONTag extracts the JSON field name from a struct tag.
//
// Takes rawTag (string) which is the raw struct tag to parse.
//
// Returns string which is the JSON field name, or empty if not found.
func extractJSONTag(rawTag string) string {
	if rawTag == "" {
		return ""
	}

	tag := strings.Trim(rawTag, "`")

	const jsonPrefix = `json:"`
	index := strings.Index(tag, jsonPrefix)
	if index == -1 {
		return ""
	}

	start := index + len(jsonPrefix)
	end := strings.Index(tag[start:], `"`)
	if end == -1 {
		return ""
	}

	jsonTag := tag[start : start+end]

	if name, _, found := strings.Cut(jsonTag, ","); found {
		return name
	}

	return jsonTag
}

// extractValidateTag extracts the validate tag value from a raw struct tag.
//
// Takes rawTag (string) which is the raw struct field tag to parse.
//
// Returns string which is the extracted validate tag value, or empty if not found.
func extractValidateTag(rawTag string) string {
	if rawTag == "" {
		return ""
	}

	tag := strings.Trim(rawTag, "`")

	const validatePrefix = `validate:"`
	index := strings.Index(tag, validatePrefix)
	if index == -1 {
		return ""
	}

	start := index + len(validatePrefix)
	end := strings.Index(tag[start:], `"`)
	if end == -1 {
		return ""
	}

	return tag[start : start+end]
}

// isOptionalField checks if a field is optional based on its type or tags.
//
// Takes field (*inspector_dto.Field) which is the field to check.
//
// Returns bool which is true if the field is a pointer type or has an omitempty tag.
func isOptionalField(field *inspector_dto.Field) bool {
	if strings.HasPrefix(field.TypeString, pointerPrefix) {
		return true
	}

	if strings.Contains(field.RawTag, "omitempty") {
		return true
	}

	return false
}

// resolveFieldJSONName returns the effective wire key for a field: the json tag name when
// present, otherwise the field name with its leading rune lower-cased. Resolving it here
// means the TypeScript interface, the generated Go wrapper and the runtime multipart key
// all read one canonical value and cannot drift.
//
// Takes rawTag (string) which is the field's raw struct tag.
// Takes fieldName (string) which is the Go field name.
//
// Returns string which is the effective wire key for the field.
func resolveFieldJSONName(rawTag, fieldName string) string {
	if name := extractJSONTag(rawTag); name != "" {
		return name
	}
	return lowerFirstRune(fieldName)
}

// lowerFirstRune returns name with its first rune lower-cased, handling multi-byte runes.
//
// Takes name (string) which is the identifier to adjust.
//
// Returns string which is name with its leading rune lower-cased.
func lowerFirstRune(name string) string {
	if name == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToLower(first)) + name[size:]
}

// isFileUploadType reports whether a field type is a piko.FileUpload, matching the base
// type name and a piko package path so a user type coincidentally named FileUpload is not
// treated as a special upload field.
//
// Takes typeString (string) which is the field's Go type string.
// Takes packagePath (string) which is the package the field type is defined in.
//
// Returns bool which is true for a piko.FileUpload field.
func isFileUploadType(typeString, packagePath string) bool {
	if strings.HasPrefix(strings.TrimPrefix(typeString, pointerPrefix), slicePrefix) {
		return false
	}
	return extractTypeName(typeString) == "FileUpload" && strings.HasPrefix(packagePath, "piko.sh/piko")
}
