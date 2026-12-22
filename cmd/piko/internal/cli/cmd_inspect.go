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

package cli

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"go/token"
	"io"
	"path/filepath"
	"piko.sh/piko/internal/gsclient"
	"strings"
	"time"

	"piko.sh/json"
	"piko.sh/periwinkle"
	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/ast/ast_adapters"
	"piko.sh/piko/internal/ast/ast_schema"
	"piko.sh/piko/internal/collection/collection_adapters"
	"piko.sh/piko/internal/collection/collection_schema"
	"piko.sh/piko/internal/collection/collection_schema/collection_pwk"
	"piko.sh/piko/internal/coordinator/coordinator_adapters"
	"piko.sh/piko/internal/coordinator/coordinator_schema"
	"piko.sh/piko/internal/generator/generator_domain"
	"piko.sh/piko/internal/generator/generator_schema"
	"piko.sh/piko/internal/i18n/i18n_adapters"
	"piko.sh/piko/internal/i18n/i18n_schema"
	"piko.sh/piko/internal/inspector/inspector_adapters"
	"piko.sh/piko/internal/inspector/inspector_schema"
	"piko.sh/piko/internal/orchestrator/orchestrator_domain"
	"piko.sh/piko/internal/orchestrator/orchestrator_schema"
	"piko.sh/piko/internal/pagecontract/pagecontract_adapters"
	"piko.sh/piko/internal/pagecontract/pagecontract_schema"
	"piko.sh/piko/internal/persistence"
	"piko.sh/piko/internal/persistence/persistence_schema"
	"piko.sh/piko/internal/quickpackages"
	"piko.sh/piko/internal/quickpackages/quickpackages_schema"
	"piko.sh/piko/internal/registry/registry_schema"
	"piko.sh/piko/internal/search/search_adapters"
	"piko.sh/piko/internal/search/search_schema"
	"piko.sh/piko/internal/storage/storage_schema"
	"piko.sh/piko/internal/templater/templater_adapters"
	"piko.sh/piko/internal/templater/templater_schema"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk"
	"piko.sh/piko/wdk/telemetry/telemetry_grpcpwk/telemetry_schema"
	"piko.sh/safeconv"
	"piko.sh/safedisk"
	"pipit.sh/pipit"
)

const (
	// inspectUsageText is the command-line help text for inspect.
	inspectUsageText = `piko inspect reads binary files and outputs their contents as JSON.

Usage:
  piko inspect [type] <file> [flags]
  piko inspect --schema <schema> [--root <record>] [--salt <hex>] [--limit <key>=<value>]...
               [--import-root <dir>] [--timeout <duration>] <frame> [flags]

When the type is omitted, it is detected from the file content: Periwinkle files by
their schema header, bytecode by its schema prefix, and WAL files by their .wal
extension.

Types:
  manifest           Inspect a manifest.bin file
  i18n               Inspect an i18n.bin file
  collection         Inspect a collection data.bin file
  search             Inspect a search_fast.bin or search_smart.bin index file
  artefact           Inspect a registry artefact payload (a row's data_pwk column)
  template_ast       Inspect a cached template AST or diagnostic list frame
  type_data          Inspect a cached type data or type cache header frame
  page_metadata      Inspect a cached page metadata frame
  annotation_entry   Inspect a cached annotation entry frame
  generation_state   Inspect a generation record, commit journal or output ledger
  export_cache       Inspect a quick packages export or listing cache frame
  wal_records        Inspect a persistence log artefact or task record
  task_config        Inspect a stored orchestrator task config
  orchestrator_tasks Inspect a stored orchestrator task payload, result or event
  storage_meta       Inspect a storage metadata sidecar or transformer chain
  telemetry          Inspect a telemetry batch or ingest acknowledgement frame
  bytecode           Inspect a compiled bytecode .bin file
  wal                Inspect a cache WAL (.wal) file
  goscript           Inspect the GoScript catalogue (.piko/gs/catalogue.json): each
                     lang="gs" script's generation, target, diagnostics and remarks

Schemas:
  --schema takes a Periwinkle schema of your project and decodes a frame written
  with it. Pass a .pwk file, a lineage directory of v<N>_<label>.pwk revisions, or
  the directory of a generated package, which maps back to its schema file. The
  schema is read at run time, so nothing needs to be generated or compiled. For a
  lineage, the revision whose identity matches the frame header is used. The root
  record comes from the frame header; --root checks that it is the one you expect.
  Imports resolve against the project's schemas directory, found below the nearest
  go.mod (PIKO_SCHEMAS_SOURCE_DIR moves it), or against --import-root.

Flags:
  --schema        Decode a frame of a project schema (.pwk file, lineage or package
                  directory)
  --root          Schema only: the root record the frame must have
  --import-root   Schema only: the directory imports resolve against (default: the
                  project's schemas directory)
  --timeout       Schema only: how long inspection may take (default 2m)
  --salt          Schema only: the fingerprint salt the frame was encoded with, in hex
  --limit         Schema only: raise a limit, such as slice-length=5000000; repeatable.
                  Keys: bytes (default 256 MiB), json-bytes (default 256 MiB), records,
                  strings, blobs, depth, dag-nodes, dag-paths, record-stride,
                  string-bytes, blob-bytes, slice-length, sections
  --compact       Compact JSON output (default: pretty-printed)
  --effective     WAL only: show only the final state per key after replay
  --parse-values  WAL only: parse JSON string values into native JSON objects

Examples:
  piko inspect dist/manifest.bin
  piko inspect manifest dist/manifest.bin
  piko inspect i18n dist/i18n.bin
  piko inspect collection dist/collections/docs/data.bin
  piko inspect search dist/collections/docs/search_fast.bin --compact
  piko inspect search dist/collections/docs/search_smart.bin
  piko inspect artefact artefact_row.bin
  piko inspect bytecode dist/pages/page_abc123/bytecode-def456.bin
  piko inspect wal .piko/wal/data.wal
  piko inspect .piko/gs/catalogue.json
  piko inspect wal .piko/wal/data.wal --effective
  piko inspect wal .piko/wal/data.wal --effective --parse-values
  piko inspect --schema schemas/order.pwk order.bin
  piko inspect --schema schemas/events --root Signup frame.bin --compact
  piko inspect --schema schemas/order --salt 6b6579 order.bin
  piko inspect --schema schemas/order.pwk --limit slice-length=5000000 order.bin

`

	// inspectTypeManifest names the compiled manifest kind.
	inspectTypeManifest = "manifest"

	// inspectTypeI18n names the compiled i18n kind.
	inspectTypeI18n = "i18n"

	// inspectTypeCollection names the static collection data kind.
	inspectTypeCollection = "collection"

	// inspectTypeSearch names the search index kind.
	inspectTypeSearch = "search"

	// inspectTypeArtefact identifies registry metadata from the data_pwk column.
	inspectTypeArtefact = "artefact"

	// inspectTypeTemplateAST names the cached template AST kind.
	inspectTypeTemplateAST = "template_ast"

	// inspectTypeTypeData names the cached type data kind.
	inspectTypeTypeData = "type_data"

	// inspectTypePageMetadata names the cached page metadata kind.
	inspectTypePageMetadata = "page_metadata"

	// inspectTypeAnnotationEntry names the cached annotation entry kind.
	inspectTypeAnnotationEntry = "annotation_entry"

	// inspectTypeGenerationState names the generation state kind.
	inspectTypeGenerationState = "generation_state"

	// inspectTypeExportCache names the quick packages export cache kind.
	inspectTypeExportCache = "export_cache"

	// inspectTypeWALRecords names the persistence log record kind.
	inspectTypeWALRecords = "wal_records"

	// inspectTypeTaskConfig names the stored orchestrator task config kind.
	inspectTypeTaskConfig = "task_config"

	// inspectTypeOrchestratorTasks names the stored orchestrator task data and event kind.
	inspectTypeOrchestratorTasks = "orchestrator_tasks"

	// inspectTypeStorageMeta names the storage metadata kind.
	inspectTypeStorageMeta = "storage_meta"

	// inspectTypeTelemetry names the telemetry batch and ingest acknowledgement kind.
	inspectTypeTelemetry = "telemetry"

	// inspectTypeBytecode names the compiled Pipit bytecode kind.
	inspectTypeBytecode = "bytecode"

	// inspectTypeWAL names the cache write-ahead log kind.
	inspectTypeWAL = "wal"

	// inspectTypeGoScript names the GoScript product catalogue kind.
	inspectTypeGoScript = "goscript"

	// inspectFlagSchema names the flag that selects a project schema.
	inspectFlagSchema = "--schema"

	// inspectFlagRoot names the flag that checks the frame's root record.
	inspectFlagRoot = "--root"

	// inspectFlagTimeout names the flag that bounds schema inspection.
	inspectFlagTimeout = "--timeout"

	// inspectFlagSalt names the flag that supplies the frame's hexadecimal fingerprint salt.
	inspectFlagSalt = "--salt"

	// inspectFlagLimit names the flag that sets a schema inspection limit.
	inspectFlagLimit = "--limit"

	// inspectFlagImportRoot names the flag that sets the base directory for imports.
	inspectFlagImportRoot = "--import-root"

	// inspectWALExtension is the file extension that identifies a WAL file during
	// auto-detection.
	inspectWALExtension = ".wal"

	// inspectMaxJSONBytes caps JSON output for built-in Periwinkle formats at 1 GiB.
	inspectMaxJSONBytes = 1 << 30
)

// inspectHandler turns the raw bytes of a file into a JSON-serialisable value.
type inspectHandler struct {
	// inspect verifies and decodes file bytes for JSON output.
	inspect func(ctx context.Context, data []byte) (any, error)

	// schema identifies the kind during detection, or is nil for other formats.
	schema *builtinSchema
}

// inspectCollectionResult is the JSON shape printed for a static collection.
type inspectCollectionResult struct {
	// Items holds one summary per collection item, in stored order.
	Items []inspectCollectionItem `json:"items"`
}

// inspectCollectionItem summarises one item of a static collection.
type inspectCollectionItem struct {
	// Metadata holds the decoded item metadata, or nil when absent or malformed.
	Metadata any `json:"metadata,omitempty"`

	// Route is the item slug.
	Route string `json:"route"`

	// MetadataError describes why the item's metadata could not be decoded.
	MetadataError string `json:"metadata_error,omitempty"`

	// ContentSize is the length in bytes of the encoded content AST.
	ContentSize int `json:"content_size,omitempty"`

	// ExcerptSize is the length in bytes of the encoded excerpt AST.
	ExcerptSize int `json:"excerpt_size,omitempty"`

	// HasContent reports whether the item carries a content AST.
	HasContent bool `json:"has_content"`

	// HasExcerpt reports whether the item carries an excerpt AST.
	HasExcerpt bool `json:"has_excerpt"`
}

// inspectFlags holds the parsed flags for the inspect subcommand.
type inspectFlags struct {
	// schemaPath names the schema file, lineage directory or generated package directory.
	schemaPath string

	// root names the expected root record, or is empty to accept any root.
	root string

	// importRoot is the directory schema imports resolve against, or empty to find the
	// project's schemas directory.
	importRoot string

	// salt holds the decoded fingerprint salt, or is empty for no salt.
	salt []byte

	// limits holds the schema inspection limits set with --limit.
	limits schemaLimits

	// timeout limits the time spent on schema inspection.
	timeout time.Duration

	// compact enables compact JSON output instead of pretty-printing.
	compact bool

	// effective shows only the final state per key after WAL replay.
	effective bool

	// parseValues decodes JSON objects and arrays stored as strings in the WAL.
	parseValues bool
}

var (
	// errInspectUnknownFile is returned when auto-detection cannot identify a file.
	errInspectUnknownFile = errors.New("cannot detect the file type; pass the type explicitly")

	// errInspectEmptyValue reports an explicitly empty flag value.
	errInspectEmptyValue = errors.New("the value is empty")

	// errInspectInvalidRoot reports a --root that is not a record name.
	errInspectInvalidRoot = errors.New("not a record name")

	// errInspectTimeoutRange reports a --timeout outside the accepted range.
	errInspectTimeoutRange = errors.New("the timeout is out of range")

	// errInspectInvalidSalt reports a --salt that is not hexadecimal.
	errInspectInvalidSalt = errors.New("the salt is not hex")

	// errInspectSaltTooLong reports a --salt over periwinkle.MaxInspectSaltBytes.
	errInspectSaltTooLong = errors.New("the salt is too long")

	// errInspectUnknownSchema reports a frame with an unknown schema and root combination.
	errInspectUnknownSchema = errors.New("periwinkle file with an unknown schema; it may have been written by a different Piko version")

	// inspectValueFlags lists the flags that take a value.
	inspectValueFlags = map[string]struct{}{
		inspectFlagSchema: {}, inspectFlagRoot: {}, inspectFlagTimeout: {}, inspectFlagSalt: {}, inspectFlagLimit: {},
		inspectFlagImportRoot: {},
	}
)

var (
	// manifestSchema inspects compiled manifests with the runtime reader's limits.
	manifestSchema = newBuiltinSchemaWithImports("manifest.pwk", pagecontract_schema.Source(), pagecontract_schema.Imports, sameLimits(func() *wire.VerifyLimits {
		return pagecontract_adapters.ManifestFrameLimits()
	}))

	// i18nSchema inspects compiled translations with the runtime reader's limits.
	i18nSchema = newBuiltinSchema("i18n.pwk", i18n_schema.Source(), sameLimits(func() *wire.VerifyLimits {
		return i18n_adapters.ManifestFrameLimits()
	}))

	// searchSchema inspects search indexes with the runtime reader's size limits, also
	// accepting frames without checksums.
	searchSchema = newBuiltinSchema("search_index.pwk", search_schema.Source(), sameLimits(search_adapters.InspectionVerifyLimits))

	// collectionSchema identifies static collections, which are summarised.
	collectionSchema = newBuiltinSchema("collection.pwk", collection_schema.Source(), sameLimits(inspectCollectionLimits))

	// artefactSchema inspects registry metadata with the registry's limits.
	artefactSchema = newBuiltinLineage(registry_schema.Revisions, rootLimits{
		"ArtefactMetadata": registry_schema.ArtefactMetaFrameLimits,
		"ProfileSettings":  registry_schema.ProfileSettingsFrameLimits,
	})

	// templateASTSchema inspects cached template ASTs and diagnostic lists.
	templateASTSchema = newBuiltinSchemaWithImports("template_ast.pwk", ast_schema.Source(), ast_schema.Imports, rootLimits{
		"TemplateAST":    ast_adapters.TemplateASTFrameLimits,
		"DiagnosticList": ast_adapters.DiagnosticListFrameLimits,
	})

	// typeDataSchema inspects cached type data.
	typeDataSchema = newBuiltinSchema("type_data.pwk", inspector_schema.Source(), rootLimits{
		"TypeData":        inspector_adapters.TypeDataFrameLimits,
		"TypeCacheHeader": inspector_adapters.TypeCacheHeaderFrameLimits,
	})

	// pageMetadataSchema inspects cached page metadata.
	pageMetadataSchema = newBuiltinSchemaWithImports("page_metadata.pwk", templater_schema.Source(), templater_schema.Imports, rootLimits{
		"PageMetadata": templater_adapters.PageMetadataFrameLimits,
	})

	// annotationEntrySchema inspects cached annotation entries.
	annotationEntrySchema = newBuiltinSchemaWithImports("annotation_entry.pwk", coordinator_schema.Source(), coordinator_schema.Imports, rootLimits{
		"AnnotationEntry": coordinator_adapters.AnnotationEntryFrameLimits,
	})

	// generationStateSchema inspects generation records, commit journals and ledgers.
	generationStateSchema = newBuiltinSchema("generation_state.pwk", generator_schema.Source(), rootLimits{
		"PageOutputLedger": generator_domain.PageOutputLedgerFrameLimits,
		"CommitJournal":    generator_domain.CommitJournalFrameLimits,
		"GenerationRecord": generator_domain.GenerationRecordFrameLimits,
	})

	// exportCacheSchema inspects quick packages export and listing cache entries.
	exportCacheSchema = newBuiltinSchema("export_cache.pwk", quickpackages_schema.Source(), rootLimits{
		"ExportEntry":  quickpackages.ExportEntryFrameLimits,
		"ListingEntry": quickpackages.ListingEntryFrameLimits,
	})

	// walRecordsSchema inspects persistence log artefact and task records.
	walRecordsSchema = newBuiltinLineage(persistence_schema.Revisions, rootLimits{
		"ArtefactRecord": persistence.ArtefactRecordFrameLimits,
		"TaskRecord":     persistence.TaskRecordFrameLimits,
	})

	// taskConfigSchema inspects stored orchestrator task configs.
	taskConfigSchema = newBuiltinLineage(orchestrator_schema.TaskConfigRevisions, rootLimits{
		"TaskConfig": orchestrator_domain.TaskConfigFrameLimits,
	})

	// orchestratorTasksSchema inspects stored orchestrator task data and events.
	orchestratorTasksSchema = newBuiltinLineage(orchestrator_schema.TaskDataRevisions, rootLimits{
		"TaskData": orchestrator_domain.TaskDataFrameLimits,
		"Event":    orchestrator_domain.EventFrameLimits,
	})

	// storageMetaSchema inspects storage metadata sidecars and transformer chains.
	storageMetaSchema = newBuiltinLineage(storage_schema.Revisions, rootLimits{
		"ObjectMetadata":   storage_schema.ObjectMetadataFrameLimits,
		"TransformerChain": storage_schema.TransformerChainFrameLimits,
	})

	// telemetrySchema inspects telemetry batches and ingest acknowledgements.
	telemetrySchema = newBuiltinLineage(telemetry_schema.Revisions, rootLimits{
		"TelemetryBatch": telemetry_grpcpwk.TelemetryBatchFrameLimits,
		"IngestAck":      telemetry_grpcpwk.IngestAckFrameLimits,
	})

	// inspectHandlers maps each file type to its decoder.
	inspectHandlers = map[string]inspectHandler{
		inspectTypeManifest:   {inspect: manifestSchema.inspect, schema: manifestSchema},
		inspectTypeI18n:       {inspect: i18nSchema.inspect, schema: i18nSchema},
		inspectTypeCollection: {inspect: withoutContext(inspectCollection), schema: collectionSchema},
		inspectTypeSearch:     {inspect: searchSchema.inspect, schema: searchSchema},
		inspectTypeArtefact:   {inspect: artefactSchema.inspect, schema: artefactSchema},
		inspectTypeBytecode:   {inspect: withoutContext(inspectBytecode), schema: nil},
		inspectTypeWAL:        {inspect: withoutContext(parseWALEntries), schema: nil},
		inspectTypeGoScript:   {inspect: withoutContext(inspectGoScriptCatalogue), schema: nil},

		inspectTypeTemplateAST:       {inspect: templateASTSchema.inspect, schema: templateASTSchema},
		inspectTypeTypeData:          {inspect: typeDataSchema.inspect, schema: typeDataSchema},
		inspectTypePageMetadata:      {inspect: pageMetadataSchema.inspect, schema: pageMetadataSchema},
		inspectTypeAnnotationEntry:   {inspect: annotationEntrySchema.inspect, schema: annotationEntrySchema},
		inspectTypeGenerationState:   {inspect: generationStateSchema.inspect, schema: generationStateSchema},
		inspectTypeExportCache:       {inspect: exportCacheSchema.inspect, schema: exportCacheSchema},
		inspectTypeWALRecords:        {inspect: walRecordsSchema.inspect, schema: walRecordsSchema},
		inspectTypeTaskConfig:        {inspect: taskConfigSchema.inspect, schema: taskConfigSchema},
		inspectTypeOrchestratorTasks: {inspect: orchestratorTasksSchema.inspect, schema: orchestratorTasksSchema},
		inspectTypeStorageMeta:       {inspect: storageMetaSchema.inspect, schema: storageMetaSchema},
		inspectTypeTelemetry:         {inspect: telemetrySchema.inspect, schema: telemetrySchema},
	}
)

// inspectCollection verifies a collection and summarises each item.
//
// The frame must have a valid checksum and match the collection schema fingerprint.
// A metadata error appears on the affected item without stopping inspection.
//
// Takes data ([]byte) which is the content of a collection data.bin file.
//
// Returns any which is an *inspectCollectionResult.
// Returns error when data fails verification.
func inspectCollection(data []byte) (any, error) {
	view, err := collection_pwk.OpenStaticCollection(data, inspectCollectionLimits())
	if err != nil {
		return nil, err
	}
	length := view.ItemsLen()
	items := make([]inspectCollectionItem, length)
	for index := range length {
		items[index] = summariseCollectionItem(view.ItemsAt(index))
	}
	return &inspectCollectionResult{Items: items}, nil
}

// summariseCollectionItem builds the inspection summary of one collection item.
//
// Takes view (collection_pwk.ContentItemView) which is the item to summarise.
//
// Returns inspectCollectionItem which includes metadata and the sizes of both ASTs.
func summariseCollectionItem(view collection_pwk.ContentItemView) inspectCollectionItem {
	contentAST := view.ContentAST()
	excerptAST := view.ExcerptAST()
	item := inspectCollectionItem{
		Route:         view.Slug(),
		HasContent:    len(contentAST) > 0,
		ContentSize:   len(contentAST),
		HasExcerpt:    len(excerptAST) > 0,
		ExcerptSize:   len(excerptAST),
		Metadata:      nil,
		MetadataError: "",
	}
	metadata, err := collection_adapters.DecodeItemMetadata(view)
	if err != nil {
		item.MetadataError = err.Error()
		return item
	}
	if metadata != nil {
		item.Metadata = metadata
	}
	return item
}

// inspectGoScriptCatalogue lists the GoScript catalogue: each lang="gs" script's
// generation, target, entry URL, native module, diagnostics and explain remarks.
//
// Takes data ([]byte) which is the content of .piko/gs/catalogue.json.
//
// Returns any which is the script count and the entries.
// Returns error when the file is not a GoScript catalogue.
func inspectGoScriptCatalogue(data []byte) (any, error) {
	entries, err := gsclient.DecodeCatalogue(data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"scripts": len(entries), "entries": entries}, nil
}

// inspectBytecode unwraps and decodes a compiled Pipit bytecode file.
//
// Takes data ([]byte) which is the content of a bytecode .bin file.
//
// Returns any which is Pipit's decoded representation.
// Returns error when the schema prefix does not match or the payload cannot be decoded.
func inspectBytecode(data []byte) (any, error) {
	payload, err := pipit.UnpackBytecode(data)
	if err != nil {
		return nil, err
	}
	return pipit.InspectBytecode(payload)
}

// RunInspectWithIO prints a file's inspection result as JSON.
//
// Flags may appear anywhere. Use --schema to inspect a project frame. Otherwise the
// command detects the file type when omitted. Only WAL files support --effective and
// --parse-values.
//
// Takes arguments ([]string) which contains the command-line arguments.
// Takes stdout (io.Writer) which receives the JSON output.
// Takes stderr (io.Writer) which receives error and diagnostic messages.
//
// Returns int which is 0 on success or 1 on error.
func RunInspectWithIO(ctx context.Context, arguments []string, stdout, stderr io.Writer) int {
	flags, positional, ok := parseInspectArgs(arguments, stderr)
	if !ok {
		return 1
	}
	if usesSchemaFlags(&flags) {
		return runSchemaInspect(ctx, newSchemaInspector(), flags, positional, stdout, stderr)
	}

	typeName, filePath, exitCode := resolveInspectRequest(positional, flags, stderr)
	if exitCode != 0 {
		return exitCode
	}

	factory, err := safedisk.NewCLIFactory(filepath.Dir(filePath))
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error creating sandbox factory: %v\n", err)
		return 1
	}

	data, exitCode := readInspectFile(factory, filePath, stderr)
	if exitCode != 0 {
		return exitCode
	}

	if typeName == "" {
		typeName, err = detectInspectType(filePath, data)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "Error detecting type of %s: %v\n", filePath, err)
			return 1
		}
		if !validateWALOnlyFlags(typeName, flags, stderr) {
			return 1
		}
	}

	result, exitCode := runInspectHandler(ctx, inspectHandlers, typeName, data, stderr)
	if exitCode != 0 {
		return exitCode
	}

	result = applyWALTransforms(result, flags)
	return marshalAndPrint(result, flags, stdout, stderr)
}

// usesSchemaFlags checks for flags that require --schema.
//
// Takes flags (*inspectFlags) which holds the parsed flags.
//
// Returns bool which is true when a schema-only flag is set.
func usesSchemaFlags(flags *inspectFlags) bool {
	return flags.schemaPath != "" || flags.root != "" || flags.importRoot != "" ||
		len(flags.salt) > 0 || flags.timeout != 0 || flags.limits.isSet()
}

// parseInspectArgs separates flags from positional arguments in any order.
//
// The --schema, --root, --salt, --limit, --import-root and --timeout flags accept a
// separate argument or a value after an equals sign.
//
// Takes arguments ([]string) which contains the raw command-line arguments.
// Takes stderr (io.Writer) which receives errors for unknown flags or invalid values.
//
// Returns inspectFlags which contains the parsed flag values.
// Returns []string which contains the positional (non-flag) arguments.
// Returns bool which is false when a flag is unknown or has a bad value.
func parseInspectArgs(arguments []string, stderr io.Writer) (inspectFlags, []string, bool) {
	var flags inspectFlags
	var positional []string

	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if !strings.HasPrefix(argument, "-") {
			positional = append(positional, argument)
			continue
		}
		name, value, hasValue := strings.Cut(argument, "=")
		if _, takesValue := inspectValueFlags[name]; takesValue {
			if !hasValue {
				index++
				value, hasValue = nextInspectValue(arguments, index)
			}
			if !applyInspectValueFlag(&flags, name, value, hasValue, stderr) {
				return flags, nil, false
			}
			continue
		}
		if !setInspectBoolFlag(&flags, argument) {
			_, _ = fmt.Fprintf(stderr, "Unknown flag: %s\n\n", argument)
			inspectUsage(stderr)
			return flags, nil, false
		}
	}

	return flags, positional, true
}

// nextInspectValue reads the value of a flag from the next argument.
//
// Takes arguments ([]string) which are the command-line arguments.
// Takes index (int) which is the position of the value.
//
// Returns string which contains the flag argument or an empty string if absent.
// Returns bool which distinguishes an empty argument from a missing one.
func nextInspectValue(arguments []string, index int) (string, bool) {
	if index >= len(arguments) {
		return "", false
	}
	return arguments[index], true
}

// applyInspectValueFlag sets a flag that takes a value, printing usage when the value is
// missing or not valid.
//
// Takes flags (*inspectFlags) which receives the flag.
// Takes name (string) which is the flag name.
// Takes value (string) which is its value.
// Takes hasValue (bool) which is false when no value was given.
// Takes stderr (io.Writer) which receives the error and usage.
//
// Returns bool which is false when the flag could not be set.
func applyInspectValueFlag(flags *inspectFlags, name, value string, hasValue bool, stderr io.Writer) bool {
	if !hasValue {
		_, _ = fmt.Fprintf(stderr, "%s needs a value\n\n", name)
		inspectUsage(stderr)
		return false
	}
	if err := setInspectValueFlag(flags, name, value); err != nil {
		_, _ = fmt.Fprintf(stderr, "Invalid %s: %v\n\n", name, err)
		inspectUsage(stderr)
		return false
	}
	return true
}

// setInspectBoolFlag sets a flag that takes no value.
//
// Takes flags (*inspectFlags) which receives the flag.
// Takes argument (string) which is the flag as given.
//
// Returns bool which is false when the flag is unknown.
func setInspectBoolFlag(flags *inspectFlags, argument string) bool {
	switch argument {
	case "--compact":
		flags.compact = true
	case "--effective":
		flags.effective = true
	case "--parse-values":
		flags.parseValues = true
	default:
		return false
	}
	return true
}

// setInspectValueFlag sets a flag that takes a value.
//
// Takes flags (*inspectFlags) which receives the flag.
// Takes name (string) which is the flag name, such as --schema.
// Takes value (string) which is its value.
//
// Returns error when the value is empty or not valid for the flag.
func setInspectValueFlag(flags *inspectFlags, name, value string) error {
	if strings.TrimSpace(value) == "" {
		return errInspectEmptyValue
	}
	switch name {
	case inspectFlagSchema:
		flags.schemaPath = value
	case inspectFlagRoot:
		if !token.IsIdentifier(value) {
			return fmt.Errorf("%w: %q is not a record name", errInspectInvalidRoot, value)
		}
		flags.root = value
	case inspectFlagTimeout:
		timeout, err := time.ParseDuration(value)
		if err != nil {
			return fmt.Errorf("reading the timeout: %w", err)
		}
		if timeout <= 0 || timeout > schemaInspectMaxTimeout {
			return fmt.Errorf("%w: %s is not between 0 and %s", errInspectTimeoutRange, timeout, schemaInspectMaxTimeout)
		}
		flags.timeout = timeout
	case inspectFlagImportRoot:
		flags.importRoot = value
	case inspectFlagSalt:
		return setInspectSalt(flags, value)
	case inspectFlagLimit:
		return flags.limits.set(value)
	}
	return nil
}

// setInspectSalt checks and stores a hexadecimal fingerprint salt.
//
// Takes flags (*inspectFlags) which receives the salt.
// Takes value (string) which is the salt in hex.
//
// Returns error which wraps errInspectSaltTooLong for an oversized salt or
// errInspectInvalidSalt if the length check passes but decoding fails.
func setInspectSalt(flags *inspectFlags, value string) error {
	if hex.DecodedLen(len(value)) > periwinkle.MaxInspectSaltBytes {
		return fmt.Errorf("%w: it is longer than %d bytes", errInspectSaltTooLong, periwinkle.MaxInspectSaltBytes)
	}
	salt, err := hex.DecodeString(value)
	if err != nil {
		return fmt.Errorf("%w: %w", errInspectInvalidSalt, err)
	}
	flags.salt = salt
	return nil
}

// resolveInspectRequest validates the optional type and required file path.
//
// A single argument names the file unless the argument matches a known type. A type
// without a file triggers the usage message.
//
// Takes positional ([]string) which contains the optional type name and file path.
// Takes flags (inspectFlags) which holds parsed flag values.
// Takes stderr (io.Writer) which receives error messages.
//
// Returns string which is the type name, or empty when it must be detected.
// Returns string which is the file path.
// Returns int which is 0 on success or 1 on validation failure.
func resolveInspectRequest(positional []string, flags inspectFlags, stderr io.Writer) (typeName, filePath string, exitCode int) {
	switch len(positional) {
	case 1:
		if _, isTypeName := inspectHandlers[positional[0]]; isTypeName {
			inspectUsage(stderr)
			return "", "", 1
		}
		return "", positional[0], 0
	case 2:
		typeName = positional[0]
		if _, found := inspectHandlers[typeName]; !found {
			_, _ = fmt.Fprintf(stderr, "Unknown type: %s\n\n", typeName)
			inspectUsage(stderr)
			return "", "", 1
		}
		if !validateWALOnlyFlags(typeName, flags, stderr) {
			return "", "", 1
		}
		return typeName, positional[1], 0
	default:
		inspectUsage(stderr)
		return "", "", 1
	}
}

// validateWALOnlyFlags reports whether the WAL-only flags are compatible with the type.
//
// Takes typeName (string) which is the requested or detected type.
// Takes flags (inspectFlags) which holds parsed flag values.
// Takes stderr (io.Writer) which receives the error and usage text on failure.
//
// Returns bool which is false when a WAL-only flag is set for another type.
func validateWALOnlyFlags(typeName string, flags inspectFlags, stderr io.Writer) bool {
	if typeName == inspectTypeWAL {
		return true
	}
	if flags.effective {
		_, _ = fmt.Fprint(stderr, "--effective is only valid for the wal type\n\n")
		inspectUsage(stderr)
		return false
	}
	if flags.parseValues {
		_, _ = fmt.Fprint(stderr, "--parse-values is only valid for the wal type\n\n")
		inspectUsage(stderr)
		return false
	}
	return true
}

// readInspectFile reads the file to inspect through a read-only sandbox.
//
// The largest built-in Periwinkle frame limit applies before file type detection.
//
// Takes factory (safedisk.Factory) which creates sandboxes for filesystem access.
// Takes filePath (string) which is the path to the file to inspect.
// Takes stderr (io.Writer) which receives error messages.
//
// Returns []byte which is the file content.
// Returns int which is 0 on success or 1 on failure.
func readInspectFile(factory safedisk.Factory, filePath string, stderr io.Writer) ([]byte, int) {
	sandbox, err := factory.Create("inspect", filepath.Dir(filePath), safedisk.ModeReadOnly)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error opening directory: %v\n", err)
		return nil, 1
	}
	data, _, err := sandbox.ReadFileLimit(filepath.Base(filePath), inspectReadLimit())
	_ = sandbox.Close()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error reading file: %v\n", err)
		return nil, 1
	}
	return data, 0
}

// detectInspectType identifies a file by its header, bytecode or extension.
//
// A valid Periwinkle header takes precedence even when the schema is unknown. Otherwise
// detection tries Pipit bytecode before checking for a .wal extension.
//
// Takes filePath (string) which is the file path, used for the extension fallback.
// Takes data ([]byte) which is the file content.
//
// Returns string which is the detected type name.
// Returns error when the file cannot be identified.
func detectInspectType(filePath string, data []byte) (string, error) {
	header, headerErr := wire.ParseHeader(data)
	if headerErr == nil {
		return detectPeriwinkleType(header)
	}
	if _, err := pipit.UnpackBytecode(data); err == nil {
		return inspectTypeBytecode, nil
	}
	if strings.EqualFold(filepath.Ext(filePath), inspectWALExtension) {
		return inspectTypeWAL, nil
	}
	if filepath.Base(filePath) == gsclient.CatalogueFileName {
		return inspectTypeGoScript, nil
	}
	return "", errInspectUnknownFile
}

// detectPeriwinkleType matches the frame header against each embedded Piko schema.
//
// Takes header (wire.Header) which is the parsed frame header.
//
// Returns string which is the matching type name.
// Returns error which wraps errInspectUnknownSchema when no known kind matches, or
// reports an embedded schema that does not parse.
func detectPeriwinkleType(header wire.Header) (string, error) {
	for typeName, handler := range inspectHandlers {
		if handler.schema == nil {
			continue
		}
		matched, err := handler.schema.matches(&header)
		if err != nil {
			return "", err
		}
		if matched {
			return typeName, nil
		}
	}
	return "", fmt.Errorf("%w (schema compatibility ID 0x%016x, root section %d)",
		errInspectUnknownSchema, header.SchemaCompatibilityID, header.RootSectionID)
}

// runInspectHandler decodes the file with the selected handler.
//
// The command reports decoder panics as inspection failures.
//
// Takes handlers (map[string]inspectHandler) which maps type names to their handlers.
// Takes typeName (string) which is the type to inspect the data as.
// Takes data ([]byte) which is the file content.
// Takes stderr (io.Writer) which receives error messages.
//
// Returns any which is the JSON-serialisable result.
// Returns int which is 0 on success or 1 on failure.
func runInspectHandler(
	ctx context.Context,
	handlers map[string]inspectHandler,
	typeName string,
	data []byte,
	stderr io.Writer,
) (result any, exitCode int) {
	handler, found := handlers[typeName]
	if !found {
		_, _ = fmt.Fprintf(stderr, "Unknown type: %s\n", typeName)
		return nil, 1
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			_, _ = fmt.Fprintf(stderr, "Error inspecting %s: decoder panicked: %v\n", typeName, recovered)
			result, exitCode = nil, 1
		}
	}()
	result, err := handler.inspect(ctx, data)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "Error inspecting %s: %v\n", typeName, err)
		return nil, 1
	}
	return result, 0
}

// applyWALTransforms filters WAL entries and parses their JSON values as requested.
//
// With both flags set, only the final entries are parsed. Without filtering, parsing
// updates the original entries in place.
//
// Takes result (any) which is the raw converted result.
// Takes flags (inspectFlags) which controls which transforms to apply.
//
// Returns any which is the transformed WAL or the original result for other formats.
func applyWALTransforms(result any, flags inspectFlags) any {
	if !flags.effective && !flags.parseValues {
		return result
	}
	walResult, ok := result.(walInspectResult)
	if !ok {
		return result
	}
	if flags.effective {
		walResult = effectiveWALResult(walResult)
	}
	if flags.parseValues {
		walResult = parseWALValues(walResult)
	}
	return walResult
}

// marshalAndPrint serialises the result to JSON and writes it to stdout.
//
// Takes result (any) which is the value to serialise.
// Takes flags (inspectFlags) which selects compact or indented output.
// Takes stdout (io.Writer) which receives the JSON output.
// Takes stderr (io.Writer) which receives error messages.
//
// Returns int which is 0 on success or 1 on marshalling or write failure.
func marshalAndPrint(result any, flags inspectFlags, stdout, stderr io.Writer) int {
	if err := writeInspectJSON(stdout, result, flags.compact); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error marshalling JSON: %v\n", err)
		return 1
	}
	return 0
}

// writeInspectJSON writes the inspection result as compact or indented JSON followed by a
// newline.
//
// Compact output copies raw JSON without validation. Indented output streams raw
// JSON to avoid holding a second copy in memory.
//
// Takes w (io.Writer) which receives the JSON.
// Takes result (any) which is the value to write.
// Takes compact (bool) which selects compact output.
//
// Returns error when marshalling, indenting or writing fails.
func writeInspectJSON(w io.Writer, result any, compact bool) error {
	raw, isRaw := result.(rawJSON)
	if !isRaw {
		marshalled, err := marshalInspectResult(result, compact)
		if err != nil {
			return err
		}
		raw = marshalled
	}
	output := bufio.NewWriter(w)
	if isRaw && !compact {
		if err := writeIndentedJSON(output, raw); err != nil {
			return err
		}
	} else if _, err := output.Write(raw); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	if err := output.WriteByte('\n'); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	if err := output.Flush(); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}
	return nil
}

// marshalInspectResult encodes a decoded inspection result.
//
// Takes result (any) which is the value to encode.
// Takes compact (bool) which selects compact output.
//
// Returns []byte which is the JSON.
// Returns error when encoding fails.
func marshalInspectResult(result any, compact bool) ([]byte, error) {
	if compact {
		return json.Marshal(result)
	}
	return json.MarshalIndent(result, "", jsonIndentUnit)
}

// inspectCollectionLimits returns the runtime reader's limits for collections.
//
// Returns *wire.VerifyLimits which is a copy of the current collection limits.
func inspectCollectionLimits() *wire.VerifyLimits {
	return new(collection_adapters.CollectionVerifyLimits())
}

// inspectReadLimit returns the largest file size accepted by any built-in Periwinkle
// inspector.
//
// Returns int64 which is the read limit in bytes.
func inspectReadLimit() int64 {
	var largest uint64
	for _, handler := range inspectHandlers {
		if handler.schema != nil {
			largest = max(largest, handler.schema.limits.maxBytes())
		}
	}
	return safeconv.Uint64ToInt64(largest)
}

// withoutContext adapts a decoder that needs no context to an inspectHandler function.
//
// Takes decode (func([]byte) (any, error)) which decodes file bytes.
//
// Returns func(context.Context, []byte) (any, error) which calls decode.
func withoutContext(decode func([]byte) (any, error)) func(context.Context, []byte) (any, error) {
	return func(_ context.Context, data []byte) (any, error) {
		return decode(data)
	}
}

// inspectUsage prints the command-line help text for inspect.
//
// Takes w (io.Writer) which receives the usage text.
func inspectUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, inspectUsageText)
}
