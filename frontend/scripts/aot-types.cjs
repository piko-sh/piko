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

// aot-types writes a type sidecar for each built framework bundle, for use by an
// ahead-of-time compiler. Each sidecar is written to
// aot/aotgen/internal/aotmanifest/aot-types/BUNDLE.js.aot-types, apart from the served
// bundles. Positions are the bundle's own lines and columns, counted from 1.
//
// Function lines. One line for each function with typed parameters:
//
//   fn START_LINE START_COLUMN END_LINE END_COLUMN KINDS
//
// KINDS holds one letter for each parameter: n (number), i (int32, a parameter declared
// `i32`), b (boolean) or a (anything else), or - when there are none. The kinds come from
// the TypeScript sources that the bundle's source map names.
//
// Number field lines. One line for each field name that the sources declare as a number
// (a class field, a constructor parameter property, or a member of an interface or object
// type):
//
//   field NAME n
//
// Record type lines. Each interface, object type alias or class whose fields are a fixed
// set of plain data is a record type:
//
//   type NAME FIELD:KIND ...
//
// Fields are listed in declared order, inherited ones first. KIND is n (a number), v
// (anything), @TYPE (another record) or []@TYPE (an array of records). A parameter whose
// type is a record is named by
//
//   rec START_LINE START_COLUMN INDEX TYPE
//
// where START_LINE and START_COLUMN match the function's `fn` line.
//
// Property access lines. For each property that a function reads or writes only on
// expressions of one record type:
//
//   use START_LINE START_COLUMN NAME TYPE
//
// Object literal lines. For each object literal in a function whose contextual type is a
// record, INDEX counting the function's literals in source order from 0:
//
//   lit START_LINE START_COLUMN INDEX TYPE
//
// Every line is a hint. The compiler checks each one, so a wrong or missing hint costs
// speed but never changes a result.
//
// Usage: node aot-types.cjs OUTPUT_DIRECTORY (BUNDLE.js | DIR)...
// Each bundle needs BUNDLE.js.map beside it. A directory stands for its readable *.es.js
// bundles. The .min. builds are skipped, because they mangle names and turn booleans into
// 0 and 1.

'use strict';

const fs = require('fs');
const path = require('path');
const Module = require('module');

// The TypeScript compiler and source-map come from core's dependencies.
const coreRequire = Module.createRequire(path.join(__dirname, '..', 'core', 'package.json'));
const ts = coreRequire('typescript');
const { SourceMapConsumer } = coreRequire('source-map');

// FUNCTION_KINDS are the nodes that are functions with parameters of their own.
const FUNCTION_KINDS = new Set([
  ts.SyntaxKind.FunctionDeclaration,
  ts.SyntaxKind.FunctionExpression,
  ts.SyntaxKind.ArrowFunction,
  ts.SyntaxKind.MethodDeclaration,
  ts.SyntaxKind.Constructor,
  ts.SyntaxKind.GetAccessor,
  ts.SyntaxKind.SetAccessor,
]);

// eachFunction calls visit with every function node of a source file.
function eachFunction(sourceFile, visit) {
  const walk = (node) => {
    if (FUNCTION_KINDS.has(node.kind)) {
      visit(node);
    }
    ts.forEachChild(node, walk);
  };
  walk(sourceFile);
}

// kindOf reads a parameter's declared kind.
function kindOf(parameter, checker) {
  if (parameter.dotDotDotToken || parameter.initializer || parameter.questionToken) {
    return 'a';
  }
  if (!parameter.type) {
    // No annotation: use the type the checker infers (a callback's parameter takes the
    // type its caller passes). It is a hint like any other.
    return checker ? checkedKind(checker, parameter.name) : 'a';
  }
  // An `i32` (a brand alias of number) marks an int32.
  if (ts.isTypeReferenceNode(parameter.type) && ts.isIdentifier(parameter.type.typeName) &&
      parameter.type.typeName.text === 'i32') {
    return 'i';
  }
  switch (parameter.type.kind) {
    case ts.SyntaxKind.NumberKeyword:
      return 'n';
    case ts.SyntaxKind.BooleanKeyword:
      return 'b';
    default:
      return 'a';
  }
}

// checkedKind reads the kind the TypeScript checker gives a node: n for number (or a number
// literal), b for boolean, a for anything else, a union included.
function checkedKind(checker, node) {
  let type;
  try {
    type = checker.getTypeAtLocation(node);
  } catch {
    return 'a';
  }
  if (!type) {
    return 'a';
  }
  const flags = type.flags;
  if ((flags & ts.TypeFlags.NumberLike) && !(flags & ts.TypeFlags.Union) && !(flags & ts.TypeFlags.EnumLike)) {
    return 'n';
  }
  if ((flags & ts.TypeFlags.BooleanLike) && !(flags & ts.TypeFlags.Union)) {
    return 'b';
  }
  return 'a';
}

// RECORD_MAX_FIELDS is the most fields a record type may have; a record layout holds 32.
const RECORD_MAX_FIELDS = 32;

// recordSymbol is the symbol an object type was declared by, when it is a named
// interface, class or object type alias.
function recordSymbol(type) {
  if (!type || (type.flags & ts.TypeFlags.Union) || !(type.flags & ts.TypeFlags.Object)) {
    return null;
  }
  return type.aliasSymbol || type.symbol || null;
}

// recordTypes collects the record types a TypeScript file declares: for each interface,
// object type alias and class, its fields as the checker sees them (inherited ones
// included), or nothing when its fields are not a fixed set of plain data (an index
// signature, a private or computed member, more fields than a layout holds). A class's
// methods and accessors are its prototype's, not its instances', and are left out.
function recordTypes(sourceFile, checker, into) {
  const walk = (node) => {
    const isAlias = ts.isTypeAliasDeclaration(node) && ts.isTypeLiteralNode(node.type);
    if ((ts.isInterfaceDeclaration(node) || ts.isClassDeclaration(node) || isAlias) && node.name) {
      const symbol = checker.getSymbolAtLocation(node.name);
      const type = symbol ? checker.getDeclaredTypeOfSymbol(symbol) : null;
      const fields = type ? recordFields(type, node, checker, ts.isClassDeclaration(node)) : null;
      if (fields !== null && !into.has(node.name.text)) {
        into.set(node.name.text, { symbol, fields, node });
      } else if (fields !== null && into.get(node.name.text).symbol !== symbol) {
        // two types of one name in the bundle's sources: neither is named
        into.get(node.name.text).ambiguous = true;
      }
    }
    ts.forEachChild(node, walk);
  };
  walk(sourceFile);
}

// recordFields reads a type's fields in declared order, or null when it is no record.
function recordFields(type, node, checker, isClass) {
  let indexed = [];
  try {
    indexed = checker.getIndexInfosOfType(type);
  } catch {
    return null;
  }
  if (indexed.length > 0) {
    return null;
  }
  const fields = [];
  for (const property of checker.getPropertiesOfType(type)) {
    const name = property.getName();
    if (!/^[A-Za-z_$][\w$]*$/.test(name)) {
      return null;
    }
    const declaration = property.valueDeclaration || (property.declarations && property.declarations[0]);
    if (declaration && ts.getCombinedModifierFlags(declaration) & ts.ModifierFlags.Static) {
      continue;
    }
    if (isClass && (property.flags & (ts.SymbolFlags.Method | ts.SymbolFlags.Accessor))) {
      continue;
    }
    fields.push({ name, property, optional: (property.flags & ts.SymbolFlags.Optional) !== 0 });
  }
  if (fields.length === 0 || fields.length > RECORD_MAX_FIELDS) {
    return null;
  }
  return fields.map((field) => ({ ...field, type: checker.getTypeOfSymbolAtLocation(field.property, node) }));
}

// fieldKind reads the sidecar kind of a record field: n for a number, @TYPE for another
// record, []@TYPE for an array of records, or v for anything else. An optional field may
// be undefined, so it is never a number.
function fieldKind(field, checker, nameOf) {
  if (field.optional) {
    return 'v';
  }
  const flags = field.type.flags;
  if ((flags & ts.TypeFlags.NumberLike) && !(flags & ts.TypeFlags.Union) && !(flags & ts.TypeFlags.EnumLike)) {
    return 'n';
  }
  if (nameOf(field.type)) {
    return `@${nameOf(field.type)}`;
  }
  if (checker.isArrayType(field.type) && field.type.typeArguments && nameOf(field.type.typeArguments[0])) {
    return `[]@${nameOf(field.type.typeArguments[0])}`;
  }
  return 'v';
}

// recordLines writes the record types as sidecar lines, each field's kind read from its
// type: a number, another record by name, an array of records, or anything.
function recordLines(records, checker) {
  const bySymbol = new Map();
  for (const [name, record] of records) {
    if (!record.ambiguous) {
      bySymbol.set(record.symbol, name);
    }
  }
  const nameOf = (type) => bySymbol.get(recordSymbol(type));
  const lines = [];
  for (const [name, record] of records) {
    if (record.ambiguous) {
      continue;
    }
    const parts = record.fields.map((field) => `${field.name}:${fieldKind(field, checker, nameOf)}`);
    lines.push(`type ${name} ${parts.join(' ')}`);
  }
  const hasField = (name, field) => {
    const record = records.get(name);
    return record !== undefined && !record.ambiguous && record.fields.some((candidate) => candidate.name === field);
  };
  return { lines, nameOf, hasField };
}

// numberFields collects the names a TypeScript file declares as number fields.
function numberFields(sourceFile, into, checker) {
  const isNumber = (type) => type && type.kind === ts.SyntaxKind.NumberKeyword;
  const walk = (node) => {
    if ((ts.isPropertyDeclaration(node) || ts.isPropertySignature(node)) && node.name && ts.isIdentifier(node.name) &&
        (isNumber(node.type) || (!node.type && checker && checkedKind(checker, node.name) === 'n'))) {
      // declared a number, or with no annotation inferred as one by the checker (`count = 0`)
      into.add(node.name.text);
    }
    if (ts.isParameter(node) && node.modifiers && node.modifiers.length > 0 && isNumber(node.type) &&
        ts.isIdentifier(node.name) && ts.isConstructorDeclaration(node.parent)) {
      into.add(node.name.text);
    }
    ts.forEachChild(node, walk);
  };
  walk(sourceFile);
}

// program is the TypeScript program the current bundle's sources are checked in, built
// once for every source the bundle names (see checkedProgram). It is null before it is
// built and undefined when the checker cannot be run.
let program = null;

// programFiles lists the files the program was built from.
let programFiles = [];

// typedCache holds the typedFunctions result for each file. Its entries hold checker
// types and symbols, which are only comparable within one program, so it is cleared
// whenever the program changes.
const typedCache = new Map();

// resetProgram starts a new program for the given files.
function resetProgram(files) {
  programFiles = files;
  program = null;
  typedCache.clear();
}

// checkedProgram returns a program that holds file, for its type checker.
function checkedProgram(file) {
  if (program === undefined) {
    return null;
  }
  if (program === null || !program.getSourceFile(file)) {
    typedCache.clear();
    try {
      programFiles = [...new Set([...programFiles, file])];
      program = ts.createProgram(programFiles, {
        noEmit: true, skipLibCheck: true, target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext,
        moduleResolution: ts.ModuleResolutionKind.Bundler, allowJs: false, strict: true, lib: ['lib.es2022.d.ts', 'lib.dom.d.ts'],
      });
    } catch {
      program = undefined;
      return null;
    }
  }
  return program;
}

// usesOf reads, for one function, the type each property is read from or written to in its
// own body (the functions inside it have their own): a map from the property's name to the
// types of the expressions it is accessed on, null standing for a type that is no object
// type. A name with exactly one record type becomes a `use` line.
function usesOf(functionNode, checker) {
  const uses = new Map();
  const walk = (node) => {
    if (node !== functionNode && FUNCTION_KINDS.has(node.kind)) {
      return;
    }
    if (ts.isPropertyAccessExpression(node) && ts.isIdentifier(node.name)) {
      let type = null;
      try {
        type = checker.getNonNullableType(checker.getTypeAtLocation(node.expression));
      } catch {
        type = null;
      }
      const name = node.name.text;
      if (!uses.has(name)) {
        uses.set(name, new Set());
      }
      uses.get(name).add(recordSymbol(type) ? type : null);
    }
    ts.forEachChild(node, walk);
  };
  walk(functionNode);
  return uses;
}

// literalsOf reads, for one function, the contextual type of each object literal in its own
// body, in source order (the order the code creates them in). A literal whose type is a
// record, an empty one included, becomes a `lit` line.
function literalsOf(functionNode, checker) {
  const literals = [];
  const walk = (node) => {
    if (node !== functionNode && FUNCTION_KINDS.has(node.kind)) {
      return;
    }
    if (ts.isObjectLiteralExpression(node)) {
      let type = null;
      try {
        type = checker.getContextualType(node);
        type = type ? checker.getNonNullableType(type) : null;
      } catch {
        type = null;
      }
      literals.push(recordSymbol(type) ? type : null);
    }
    ts.forEachChild(node, walk);
  };
  walk(functionNode);
  return literals;
}

// typedFunctions indexes a TypeScript file's functions by where their name or first token
// starts (line:column, 1-based), with their parameters' kinds.
function typedFunctions(file) {
  if (typedCache.has(file)) {
    return typedCache.get(file);
  }
  const index = new Map();
  index.fields = new Set();
  index.records = new Map();
  if (fs.existsSync(file)) {
    const fileProgram = checkedProgram(file);
    const checker = fileProgram ? fileProgram.getTypeChecker() : null;
    const source = (fileProgram && fileProgram.getSourceFile(file)) ||
      ts.createSourceFile(file, fs.readFileSync(file, 'utf8'), ts.ScriptTarget.Latest, true, ts.ScriptKind.TS);
    numberFields(source, index.fields, checker);
    if (checker) {
      recordTypes(source, checker, index.records);
    }
    eachFunction(source, (node) => {
      // A `this` parameter is not in the JavaScript, and a rest parameter is not counted
      // among a function's arguments.
      const counted = node.parameters
        .filter((parameter) => !parameter.dotDotDotToken && !(ts.isIdentifier(parameter.name) && parameter.name.text === 'this'));
      const kinds = counted.map((parameter) => kindOf(parameter, checker)).join('');
      // each parameter's type, for the ones that are records
      const types = counted.map((parameter) => {
        if (!checker || parameter.initializer || parameter.questionToken) {
          return null;
        }
        try {
          return checker.getTypeAtLocation(parameter.name);
        } catch {
          return null;
        }
      });
      const uses = checker ? usesOf(node, checker) : new Map();
      const literals = checker ? literalsOf(node, checker) : [];
      for (const at of [node.getStart(source), node.name ? node.name.getStart(source) : -1]) {
        if (at >= 0) {
          const position = source.getLineAndCharacterOfPosition(at);
          index.set(`${position.line + 1}:${position.character}`, { kinds, types, uses, literals });
        }
      }
    });
  }
  typedCache.set(file, index);
  return index;
}

async function sidecar(bundle, outputDirectory) {
  const mapPath = `${bundle}.map`;
  const raw = JSON.parse(fs.readFileSync(mapPath, 'utf8'));
  const text = fs.readFileSync(bundle, 'utf8');
  const output = ts.createSourceFile(bundle, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.JS);
  const lines = [];
  let typed = 0;
  // One program for every source the bundle maps from, checked once.
  resetProgram(raw.sources.map((name) => path.resolve(path.dirname(mapPath), name)).filter((file) => fs.existsSync(file)));
  if (programFiles.length > 0) {
    checkedProgram(programFiles[0]);
  }
  // The record types of every source the bundle maps from, by name; a name two sources
  // give to different types names neither.
  const records = new Map();
  for (const name of raw.sources) {
    for (const [typeName, record] of typedFunctions(path.resolve(path.dirname(mapPath), name)).records) {
      if (!records.has(typeName)) {
        records.set(typeName, record);
      } else if (records.get(typeName).symbol !== record.symbol) {
        records.get(typeName).ambiguous = true;
      }
    }
  }
  const checker = program ? program.getTypeChecker() : null;
  const written = checker ? recordLines(records, checker) : { lines: [], nameOf: () => undefined, hasField: () => false };
  await SourceMapConsumer.with(raw, null, (consumer) => {
    eachFunction(output, (node) => {
      const startPos = node.getStart(output);
      const start = output.getLineAndCharacterOfPosition(startPos);
      const end = output.getLineAndCharacterOfPosition(node.getEnd());
      // The original position of the function, or of its name.
      let kinds = null;
      let types = [];
      let uses = new Map();
      let literals = [];
      for (const at of [startPos, node.name ? node.name.getStart(output) : -1]) {
        if (at < 0 || kinds !== null) {
          continue;
        }
        const position = output.getLineAndCharacterOfPosition(at);
        const original = consumer.originalPositionFor({ line: position.line + 1, column: position.character });
        if (original.source == null) {
          continue;
        }
        const file = path.resolve(path.dirname(mapPath), original.source);
        const found = typedFunctions(file).get(`${original.line}:${original.column}`);
        const counted = node.parameters.filter((parameter) => !parameter.dotDotDotToken).length;
        if (found !== undefined && found.kinds.length === counted) {
          kinds = found.kinds;
          types = found.types;
          uses = found.uses || uses;
          literals = found.literals || literals;
        }
      }
      // the parameters that are records, by index
      const recordParameters = [];
      if (kinds !== null) {
        types.forEach((type, index) => {
          const name = type ? written.nameOf(type) : undefined;
          if (name && kinds[index] === 'a') {
            recordParameters.push(`rec ${start.line + 1} ${start.character + 1} ${index} ${name}`);
          }
        });
      }
      // the record type each property is accessed on in this function, where the checker
      // gives the name one type and that type is a record with a field of the name
      const used = [];
      if (kinds !== null) {
        for (const [name, typesOfName] of uses) {
          if (typesOfName.size !== 1) {
            continue;
          }
          const type = [...typesOfName][0];
          const recordName = type ? written.nameOf(type) : undefined;
          if (recordName && written.hasField(recordName, name)) {
            used.push(`use ${start.line + 1} ${start.character + 1} ${name} ${recordName}`);
          }
        }
      }
      // the object literals whose contextual type is a record, by their order in the function
      if (kinds !== null) {
        literals.forEach((type, index) => {
          const recordName = type ? written.nameOf(type) : undefined;
          if (recordName) {
            used.push(`lit ${start.line + 1} ${start.character + 1} ${index} ${recordName}`);
          }
        });
      }
      if (kinds !== null && (/[nbi]/.test(kinds) || recordParameters.length > 0 || used.length > 0)) {
        typed++;
        lines.push(`fn ${start.line + 1} ${start.character + 1} ${end.line + 1} ${end.character + 1} ${kinds || '-'}`);
        lines.push(...recordParameters);
        lines.push(...used);
      }
    });
  });
  // The number fields of every source the bundle maps from.
  const fields = new Set();
  for (const name of raw.sources) {
    for (const field of typedFunctions(path.resolve(path.dirname(mapPath), name)).fields) {
      fields.add(field);
    }
  }
  for (const field of [...fields].sort()) {
    lines.push(`field ${field} n`);
  }
  lines.push(...written.lines);
  // Beside the built bundles, but not among them: they are served, and a sidecar is not.
  fs.mkdirSync(outputDirectory, { recursive: true });
  fs.writeFileSync(path.join(outputDirectory, `${path.basename(bundle)}.aot-types`), `${['#piko.aot-types/1', ...lines].join('\n')}\n`);
  return typed;
}

// bundles expands the arguments: a directory's readable bundles, or a bundle itself.
function bundles(args) {
  const result = [];
  for (const argument of args) {
    if (fs.statSync(argument).isDirectory()) {
      for (const name of fs.readdirSync(argument).sort()) {
        if (name.endsWith('.es.js') && !name.includes('.min.') && fs.existsSync(path.join(argument, `${name}.map`))) {
          result.push(path.join(argument, name));
        }
      }
    } else {
      result.push(argument);
    }
  }
  return result;
}

(async () => {
  const [outputDirectory, ...inputs] = process.argv.slice(2);
  if (!outputDirectory || inputs.length === 0) {
    throw new Error('usage: aot-types.cjs OUTPUT_DIRECTORY BUNDLE_OR_DIRECTORY...');
  }
  for (const bundle of bundles(inputs)) {
    const typed = await sidecar(bundle, outputDirectory);
    console.log(`aot-types: ${path.basename(bundle)}: ${typed} functions with typed parameters`);
  }
})().catch((error) => {
  console.error(`aot-types: ${error.stack || error}`);
  process.exit(1);
});
