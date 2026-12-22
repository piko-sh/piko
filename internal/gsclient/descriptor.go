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

package gsclient

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// HostSpecifier is the import path of piko's component API for GoScript scripts.
	HostSpecifier = "piko.sh/pkc"

	// stateTypeName is the struct a component's state and props come from.
	stateTypeName = "State"

	// createFunctionName is the component constructor.
	createFunctionName = "Create"

	// stateMethodName returns the state the template reads.
	stateMethodName = "State"
)

// Lifecycle method names a component may declare.
const (
	// LifecycleConnected runs when the element connects to the document.
	LifecycleConnected = "Connected"

	// LifecycleDisconnected runs when the element leaves the document.
	LifecycleDisconnected = "Disconnected"

	// LifecycleUpdated runs after a render that changed state.
	LifecycleUpdated = "Updated"

	// LifecycleSetProps receives the state after an attribute changed a prop.
	LifecycleSetProps = "SetProps"
)

// ErrDescriptor is wrapped by every error Describe returns.
var ErrDescriptor = errors.New("invalid GoScript component")

// Field is one State field as the template sees it.
type Field struct {
	// Name is the Go field name.
	Name string

	// JSName is the property name in JavaScript: the js tag, the json tag, or the lower
	// camel case of Name.
	JSName string

	// GoType is the field's Go type as written.
	GoType string

	// TSType is the TypeScript type of the property.
	TSType string

	// Zero is the TypeScript literal of the zero value.
	Zero string
}

// Handler is an exported method (component) or function (page) the template can call.
type Handler struct {
	// Name is the Go name.
	Name string

	// JSName is the projected JavaScript name, which p-on attributes use.
	JSName string

	// TakesEvent reports whether the handler takes one pkc.Event.
	TakesEvent bool
}

// Descriptor is what piko needs to know about a GoScript script to bind it.
type Descriptor struct {
	// Package is the Go package name.
	Package string

	// ComponentType is the type Create returns, without the pointer.
	ComponentType string

	// HostImport is the local name of the piko.sh/pkc import, or "" when it is not
	// imported.
	HostImport string

	// Fields lists the State fields in declaration order.
	Fields []Field

	// Handlers lists the callable methods or functions in source order.
	Handlers []Handler

	// Lifecycle names the lifecycle methods the component declares.
	Lifecycle map[string]bool

	// CreateTakesState reports whether Create takes the initial State.
	CreateTakesState bool

	// HasStateMethod reports whether the component declares State() State.
	HasStateMethod bool
}

// HasLifecycle reports whether the component declares method name.
func (d *Descriptor) HasLifecycle(name string) bool {
	return d.Lifecycle[name]
}

// Describe reads the descriptor of a GoScript component (component true) or page
// script. Source is the script's text; it must parse as Go.
func Describe(source string, component bool) (*Descriptor, error) {
	fileSet := token.NewFileSet()
	file, err := parser.ParseFile(fileSet, "client.gs", source, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDescriptor, err)
	}
	descriptor := &Descriptor{Package: file.Name.Name, Lifecycle: map[string]bool{}}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if path != HostSpecifier {
			continue
		}
		descriptor.HostImport = "pkc"
		if spec.Name != nil {
			descriptor.HostImport = spec.Name.Name
		}
	}
	descriptor.Fields = stateFields(file)
	if component {
		err = describeComponent(file, descriptor)
	} else {
		describePage(file, descriptor)
	}
	if err != nil {
		return nil, err
	}
	return descriptor, nil
}

// describeComponent finds Create and the methods of the type it returns.
func describeComponent(file *ast.File, descriptor *Descriptor) error {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil || function.Name.Name != createFunctionName {
			continue
		}
		results := function.Type.Results
		if results == nil || len(results.List) != 1 {
			return fmt.Errorf("%w: Create must return one *T", ErrDescriptor)
		}
		star, ok := results.List[0].Type.(*ast.StarExpr)
		if !ok {
			return fmt.Errorf("%w: Create must return a pointer to the component type", ErrDescriptor)
		}
		name, ok := star.X.(*ast.Ident)
		if !ok {
			return fmt.Errorf("%w: Create must return a pointer to a type of this package", ErrDescriptor)
		}
		descriptor.ComponentType = name.Name
		params := flatParams(function.Type.Params)
		descriptor.CreateTakesState = len(params) == 2 && typeString(params[1]) == stateTypeName
		if len(params) == 0 || len(params) > 2 {
			return fmt.Errorf("%w: Create takes (pkc.Context) or (pkc.Context, State)", ErrDescriptor)
		}
	}
	if descriptor.ComponentType == "" {
		return fmt.Errorf("%w: a component script declares func Create(ctx pkc.Context, initial State) *T", ErrDescriptor)
	}
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv == nil || len(function.Recv.List) != 1 || !function.Name.IsExported() {
			continue
		}
		if receiverName(function.Recv.List[0].Type) != descriptor.ComponentType {
			continue
		}
		name := function.Name.Name
		params := flatParams(function.Type.Params)
		switch name {
		case stateMethodName:
			descriptor.HasStateMethod = len(params) == 0
			continue
		case LifecycleConnected, LifecycleDisconnected, LifecycleUpdated:
			descriptor.Lifecycle[name] = len(params) == 0
			continue
		case LifecycleSetProps:
			descriptor.Lifecycle[name] = len(params) == 1 && typeString(params[0]) == stateTypeName
			continue
		}
		if handler, ok := newHandler(name, params, descriptor.HostImport); ok {
			descriptor.Handlers = append(descriptor.Handlers, handler)
		}
	}
	if len(descriptor.Fields) > 0 && !descriptor.HasStateMethod {
		return fmt.Errorf("%w: a component with a State struct declares func (c *%s) State() State", ErrDescriptor, descriptor.ComponentType)
	}
	return nil
}

// describePage lists the exported package functions of a page script.
func describePage(file *ast.File, descriptor *Descriptor) {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Recv != nil || !function.Name.IsExported() {
			continue
		}
		if handler, ok := newHandler(function.Name.Name, flatParams(function.Type.Params), descriptor.HostImport); ok {
			descriptor.Handlers = append(descriptor.Handlers, handler)
		}
	}
}

// newHandler accepts a function of no parameters or one pkc.Event.
func newHandler(name string, params []ast.Expr, hostImport string) (Handler, bool) {
	handler := Handler{Name: name, JSName: LowerCamel(name)}
	switch len(params) {
	case 0:
		return handler, true
	case 1:
		if hostImport != "" && typeString(params[0]) == hostImport+".Event" {
			handler.TakesEvent = true
			return handler, true
		}
	}
	return Handler{}, false
}

// stateFields lists the exported fields of the State struct.
func stateFields(file *ast.File) []Field {
	var fields []Field
	for _, declaration := range file.Decls {
		general, ok := declaration.(*ast.GenDecl)
		if !ok || general.Tok != token.TYPE {
			continue
		}
		for _, spec := range general.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok || typeSpec.Name.Name != stateTypeName {
				continue
			}
			structType, ok := typeSpec.Type.(*ast.StructType)
			if !ok {
				continue
			}
			for _, field := range structType.Fields.List {
				goType := typeString(field.Type)
				tsType, zero := tsTypeOf(goType)
				var tag reflect.StructTag
				if field.Tag != nil {
					unquoted, _ := strconv.Unquote(field.Tag.Value)
					tag = reflect.StructTag(unquoted)
				}
				for _, name := range field.Names {
					if !name.IsExported() {
						continue
					}
					fields = append(fields, Field{Name: name.Name, JSName: fieldJSName(name.Name, tag), GoType: goType, TSType: tsType, Zero: zero})
				}
			}
		}
	}
	return fields
}

// fieldJSName applies goscript's projection: the js tag, then the json tag, then lower
// camel case.
func fieldJSName(name string, tag reflect.StructTag) string {
	for _, key := range []string{"js", "json"} {
		if value, ok := tag.Lookup(key); ok {
			if tagName, _, _ := strings.Cut(value, ","); tagName != "" && tagName != "-" {
				return tagName
			}
		}
	}
	return LowerCamel(name)
}

// tsTypeOf maps a State field's Go type to its TypeScript type and zero literal.
func tsTypeOf(goType string) (tsType, zero string) {
	switch goType {
	case "string":
		return "string", `""`
	case "bool":
		return "boolean", "false"
	case "int", "int8", "int16", "int32", "uint8", "uint16", "uint32", "byte", "rune", "float32", "float64", "uint":
		return "number", "0"
	case "int64", "uint64":
		return "bigint", "0n"
	}
	return "unknown", "null"
}

// LowerCamel projects an exported Go name as goscript does: the leading run of capitals
// is lowered, keeping the last one when a lower-case letter follows (URL → url,
// HTTPServer → httpServer, SetZone → setZone).
func LowerCamel(name string) string {
	runes := []rune(name)
	run := 0
	for run < len(runes) && unicode.IsUpper(runes[run]) {
		run++
	}
	if run == 0 {
		return name
	}
	if run > 1 && run < len(runes) && unicode.IsLower(runes[run]) {
		run--
	}
	for index := range run {
		runes[index] = unicode.ToLower(runes[index])
	}
	return string(runes)
}

// flatParams lists one type expression per parameter.
func flatParams(list *ast.FieldList) []ast.Expr {
	if list == nil {
		return nil
	}
	var params []ast.Expr
	for _, field := range list.List {
		count := max(len(field.Names), 1)
		for range count {
			params = append(params, field.Type)
		}
	}
	return params
}

// receiverName returns T for a receiver of type T or *T.
func receiverName(expression ast.Expr) string {
	if star, ok := expression.(*ast.StarExpr); ok {
		expression = star.X
	}
	if ident, ok := expression.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

// typeString prints a simple type expression.
func typeString(expression ast.Expr) string {
	switch node := expression.(type) {
	case *ast.Ident:
		return node.Name
	case *ast.SelectorExpr:
		return typeString(node.X) + "." + node.Sel.Name
	case *ast.StarExpr:
		return "*" + typeString(node.X)
	case *ast.ArrayType:
		return "[]" + typeString(node.Elt)
	}
	return ""
}

// isIdentifier reports whether name is a JavaScript identifier piko can emit as is.
func isIdentifier(name string) bool {
	if name == "" {
		return false
	}
	for index, r := range name {
		if r == '_' || r == '$' || unicode.IsLetter(r) || (index > 0 && unicode.IsDigit(r)) {
			continue
		}
		return false
	}
	return utf8.ValidString(name)
}
