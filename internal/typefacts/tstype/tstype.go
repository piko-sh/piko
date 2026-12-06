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

package tstype

import (
	"fmt"
	"strings"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/typefacts"
)

const (
	// unknownType is the TypeScript type of a value with no static shape.
	unknownType = "unknown"

	// stringType is TypeScript's string type.
	stringType = "string"

	// numberType is TypeScript's number type.
	numberType = "number"

	// booleanType is TypeScript's boolean type.
	booleanType = "boolean"

	// errorType is the TypeScript type of a Go error value.
	errorType = "Error" + nullableSuffix

	// timePackagePath is the import path of package time.
	timePackagePath = "time"

	// timeTypeName is the name of time.Time within its package.
	timeTypeName = "Time"

	// uuidTypeName is the name every UUID type is recognised by, whatever its package.
	uuidTypeName = "UUID"

	// arraySuffix turns an element type into an array type.
	arraySuffix = "[]"

	// nullableSuffix marks a type that may be null.
	nullableSuffix = " | null"

	// pointerPrefix starts a Go pointer type string.
	pointerPrefix = "*"

	// slicePrefix starts a Go slice type string.
	slicePrefix = "[]"

	// mapPrefix starts a Go map type string.
	mapPrefix = "map["

	// typeArgumentsOpen opens the type argument list of a Go generic instantiation.
	typeArgumentsOpen = '['

	// typeArgumentsClose closes the type argument list of a Go generic instantiation.
	typeArgumentsClose = ']'

	// genericOpen opens a TypeScript generic type's argument list.
	genericOpen = "<"

	// genericClose closes a TypeScript generic type's argument list.
	genericClose = ">"

	// argumentSeparator separates the arguments of a TypeScript generic type.
	argumentSeparator = ", "

	// nonNameCharacters are the characters that cannot appear in a qualified type name.
	nonNameCharacters = " *[](){},;<"
)

// Mode selects which TypeScript form a Go type maps to.
type Mode int

const (
	// ModeDeclared maps a type as declared, naming time.Time as Time.
	ModeDeclared Mode = iota

	// ModeWire maps a type to its JSON wire form, so time.Time, UUIDs and byte slices
	// (base64 encoded) are strings.
	ModeWire
)

// Of returns the TypeScript type of an encoded field.
//
// Takes field (*inspector_dto.Field) which is the field's type facts.
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the TypeScript type.
func Of(field *inspector_dto.Field, mode Mode) string {
	if field == nil {
		return unknownType
	}
	if field.CompositeType == inspector_dto.CompositeTypeNone || field.CompositeType == inspector_dto.CompositeTypeGeneric {
		return named(namedType{typeString: field.TypeString, underlying: field.UnderlyingTypeString, canonical: field.CanonicalTypeString}, mode)
	}
	return composite(field.CompositeType, field.CompositeParts, mode)
}

// OfTypeString returns the TypeScript type of a Go type string, for callers that hold
// only the string. Slices, maps and pointers are read from its prefix.
//
// Takes typeString (string) which is the Go type, such as "[]*pkg.Item".
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the TypeScript type.
func OfTypeString(typeString string, mode Mode) string {
	switch {
	case strings.HasPrefix(typeString, pointerPrefix):
		return OfTypeString(typeString[len(pointerPrefix):], mode) + nullableSuffix
	case strings.HasPrefix(typeString, slicePrefix):
		element := typeString[len(slicePrefix):]
		if mode == ModeWire && isByte(element) {
			return stringType
		}
		return arrayOf(OfTypeString(element, mode))
	case strings.HasPrefix(typeString, mapPrefix):
		key, value, ok := splitMapType(typeString)
		if !ok {
			return fmt.Sprintf("Record<%s, %s>", stringType, unknownType)
		}
		return fmt.Sprintf("Record<%s, %s>", OfTypeString(key, mode), OfTypeString(value, mode))
	default:
		return named(namedType{typeString: typeString, underlying: "", canonical: ""}, mode)
	}
}

// composite maps a slice, array, map or pointer.
//
// Takes kind (inspector_dto.CompositeType) which is the composite kind.
// Takes parts ([]*inspector_dto.CompositePart) which are its element types.
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the TypeScript type.
func composite(kind inspector_dto.CompositeType, parts []*inspector_dto.CompositePart, mode Mode) string {
	switch kind {
	case inspector_dto.CompositeTypeSlice:
		if mode == ModeWire && len(parts) > 0 && isBytePart(parts[0]) {
			return stringType
		}
		return arrayOf(firstPart(parts, mode))
	case inspector_dto.CompositeTypeArray:
		return arrayOf(firstPart(parts, mode))
	case inspector_dto.CompositeTypeMap:
		keyType, valueType := stringType, unknownType
		for _, part := range parts {
			switch part.Role {
			case "key":
				keyType = ofPart(part, mode)
			case "value":
				valueType = ofPart(part, mode)
			}
		}
		return fmt.Sprintf("Record<%s, %s>", keyType, valueType)
	case inspector_dto.CompositeTypePointer:
		return firstPart(parts, mode) + nullableSuffix
	default:
		return unknownType
	}
}

// arrayOf returns the array type of an element type, parenthesising a union so the array
// applies to all of it.
//
// Takes element (string) which is the element's TypeScript type.
//
// Returns string which is the array type.
func arrayOf(element string) string {
	if strings.Contains(element, " | ") {
		return "(" + element + ")" + arraySuffix
	}
	return element + arraySuffix
}

// firstPart maps a composite's element type.
//
// Takes parts ([]*inspector_dto.CompositePart) which are the composite's parts.
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the element's TypeScript type, or unknown without one.
func firstPart(parts []*inspector_dto.CompositePart, mode Mode) string {
	if len(parts) == 0 {
		return unknownType
	}
	return ofPart(parts[0], mode)
}

// ofPart maps one composite part.
//
// Takes part (*inspector_dto.CompositePart) which is the part.
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the part's TypeScript type.
func ofPart(part *inspector_dto.CompositePart, mode Mode) string {
	if part == nil {
		return unknownType
	}
	if part.CompositeType == inspector_dto.CompositeTypeNone || part.CompositeType == inspector_dto.CompositeTypeGeneric {
		return named(namedType{typeString: part.TypeString, underlying: part.UnderlyingTypeString, canonical: part.CanonicalTypeString}, mode)
	}
	return composite(part.CompositeType, part.CompositeParts, mode)
}

// namedType is a named or predeclared type as the type facts describe it.
type namedType struct {
	// typeString is the type as written, qualified by the package alias.
	typeString string

	// underlying is its underlying type string, used when that is predeclared.
	underlying string

	// canonical is the type qualified by its package's import path, or empty when unknown.
	canonical string
}

// named maps a named or predeclared type.
//
// Takes typ (namedType) which is the type.
// Takes mode (Mode) which selects the declared or wire form.
//
// Returns string which is the TypeScript type.
func named(typ namedType, mode Mode) string {
	if mode == ModeWire && isWireString(typ) {
		return stringType
	}
	checked := typ.typeString
	if typ.underlying != "" && typefacts.IsPredeclared(typ.underlying) {
		checked = typ.underlying
	}
	if typefacts.IsPredeclared(checked) {
		return predeclared(checked)
	}
	head, arguments, generic := SplitTypeArguments(checked)
	if !generic {
		return unqualifiedName(checked)
	}
	mapped := make([]string, len(arguments))
	for index, argument := range arguments {
		mapped[index] = OfTypeString(argument, mode)
	}
	return unqualifiedName(head) + genericOpen + strings.Join(mapped, argumentSeparator) + genericClose
}

// unqualifiedName drops the package qualifier from a type name, looking only before any
// type argument list so a qualified argument is never mistaken for the name.
//
// Takes name (string) which is the type name, qualified by an alias or an import path.
//
// Returns string which is the name within its package.
func unqualifiedName(name string) string {
	end := strings.IndexByte(name, typeArgumentsOpen)
	if end < 0 {
		end = len(name)
	}
	if separator := strings.LastIndexByte(name[:end], '.'); separator >= 0 {
		return name[separator+1:]
	}
	return name
}

// SplitTypeArguments splits a generic type into its name and ordered type arguments.
//
// Takes typeString (string) which is the type as written or in canonical form.
//
// Returns head (string) which is the type name, including any package qualifier.
// Returns arguments ([]string) which holds each type argument in order.
// Returns ok (bool) which reports whether the name and bracket depth permitted a split.
func SplitTypeArguments(typeString string) (head string, arguments []string, ok bool) {
	open := strings.IndexByte(typeString, typeArgumentsOpen)
	if open <= 0 || typeString[len(typeString)-1] != typeArgumentsClose || strings.ContainsAny(typeString[:open], nonNameCharacters) {
		return "", nil, false
	}
	depth := 0
	start := open + 1
	for index := open; index < len(typeString); index++ {
		switch typeString[index] {
		case '[', '(', '{':
			depth++
		case ']', ')', '}':
			depth--
			if depth == 0 && index != len(typeString)-1 {
				return "", nil, false
			}
		case ',':
			if depth == 1 {
				arguments = append(arguments, strings.TrimSpace(typeString[start:index]))
				start = index + 1
			}
		}
	}
	if depth != 0 {
		return "", nil, false
	}
	return typeString[:open], append(arguments, strings.TrimSpace(typeString[start:len(typeString)-1])), true
}

// predeclared maps a predeclared Go type by its kind.
//
// Takes name (string) which is the predeclared type's name.
//
// Returns string which is the TypeScript type, or unknown for complex numbers and the
// interfaces other than error.
func predeclared(name string) string {
	if name == typefacts.NameError {
		return errorType
	}
	switch typefacts.BasicKind(name) {
	case typefacts.KindString:
		return stringType
	case typefacts.KindSignedInteger, typefacts.KindUnsignedInteger, typefacts.KindFloat:
		return numberType
	case typefacts.KindBool:
		return booleanType
	default:
		return unknownType
	}
}

// isWireString reports whether a named type encodes as a JSON string.
//
// A canonical type string identifies aliases of time.Time. Without one, the check uses
// the written type.
//
// Takes typ (namedType) which is the type.
//
// Returns bool which is true for time.Time and UUID types.
func isWireString(typ namedType) bool {
	if key, ok := typefacts.KeyOfCanonical(typ.canonical); ok {
		return (key.PackagePath == timePackagePath && key.Name == timeTypeName) || (key.PackagePath != "" && key.Name == uuidTypeName)
	}
	return typ.typeString == timePackagePath+"."+timeTypeName || strings.HasSuffix(typ.typeString, "."+uuidTypeName)
}

// isBytePart reports whether a composite part is the byte element of a byte slice.
//
// Takes part (*inspector_dto.CompositePart) which is the element part.
//
// Returns bool which is true for byte and uint8.
func isBytePart(part *inspector_dto.CompositePart) bool {
	return part != nil && part.CompositeType == inspector_dto.CompositeTypeNone && isByte(part.TypeString)
}

// isByte reports whether a type string names the byte type.
//
// Takes typeString (string) which is the type as written.
//
// Returns bool which is true for byte and uint8.
func isByte(typeString string) bool {
	return typeString == typefacts.NameByte || typeString == typefacts.NameUint8
}

// splitMapType splits a map type string into its key and value types.
//
// Takes typeString (string) which starts with "map[".
//
// Returns key (string) which is the key type.
// Returns value (string) which is the value type.
// Returns ok (bool) which is false when the brackets do not balance.
func splitMapType(typeString string) (key, value string, ok bool) {
	depth := 0
	for index := len(mapPrefix) - 1; index < len(typeString); index++ {
		switch typeString[index] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return typeString[len(mapPrefix):index], typeString[index+1:], true
			}
		}
	}
	return "", "", false
}
