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

package search_domain

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/search/search_dto"
	"piko.sh/safeconv"
)

const (
	// idfSmoothing is the BM25 smoothing term added to both sides of the inverse document
	// frequency ratio so rare and common terms stay finite.
	idfSmoothing = 0.5

	// maxSkippedDocumentExamples bounds the number of skipped document routes logged after a
	// build.
	maxSkippedDocumentExamples = 5
)

var (
	// errNoIndexEncoder reports an attempt to encode an index without an encoder.
	errNoIndexEncoder = errors.New("index builder has no binary index encoder")

	// errNoSearchableText is returned when a content item has no text to index.
	errNoSearchableText = errors.New("no searchable text found")
)

// IndexBuilder builds search indexes from collection items.
//
// BuildIndex supports concurrent calls when the supplied encoder does.
type IndexBuilder struct {
	// encoder writes the binary index.
	encoder IndexEncoderPort
}

// NewIndexBuilder creates an index builder backed by a binary encoder.
//
// Takes encoder (IndexEncoderPort) which writes binary indexes.
//
// Returns *IndexBuilder which is ready for use.
func NewIndexBuilder(encoder IndexEncoderPort) *IndexBuilder {
	return &IndexBuilder{encoder: encoder}
}

// BuildIndex constructs a search index from collection items.
//
// Items keep their positions as document IDs even when they have no searchable text.
// If config.Language is empty, the first item's metadata selects the language with
// English as the fallback.
//
// Takes collectionName (string) which identifies the collection being indexed.
// Takes items ([]collection_dto.ContentItem) which provides the content to index.
// Takes mode (search_dto.SearchMode) which specifies the search mode to use.
// Takes config (IndexBuildConfig) which controls indexing behaviour.
//
// Returns []byte which contains the serialised index data.
// Returns error when indexing detects cancellation or the index cannot be encoded.
func (ib *IndexBuilder) BuildIndex(
	ctx context.Context,
	collectionName string,
	items []collection_dto.ContentItem,
	mode search_dto.SearchMode,
	config IndexBuildConfig,
) ([]byte, error) {
	if config.Language == "" {
		config.Language = ib.detectLanguage(items)
	}

	analysisConfig := ib.createAnalysisConfig(mode, config)

	stemmer := linguistics_domain.CreateStemmer(config.Language)
	analyser := linguistics_domain.NewAnalyser(analysisConfig, linguistics_domain.WithStemmer(stemmer))

	index, docMeta, skipped, err := ib.buildInvertedIndex(ctx, items, analyser)
	if err != nil {
		return nil, fmt.Errorf("building inverted index: %w", err)
	}
	reportSkippedDocuments(ctx, collectionName, skipped)

	corpusStats := ib.calculateCorpusStats(docMeta)

	ib.calculateIDF(index, corpusStats.TotalDocuments)

	termTexts := sortedTermKeys(index)

	var phoneticMap map[string][]uint32
	if mode == search_dto.SearchModeSmart {
		phoneticMap = ib.buildPhoneticMap(index, termTexts)
	}

	built := buildIndexDTO(collectionName, mode, indexTerms{byText: index, sorted: termTexts}, docMeta, phoneticMap, corpusStats, config)
	data, err := ib.encodeIndex(&built)
	if err != nil {
		return nil, fmt.Errorf("encoding index: %w", err)
	}

	return data, nil
}

// encodeIndex serialises a built index with the builder's encoder.
//
// Takes built (*search_dto.BuiltIndex) which is the built index.
//
// Returns []byte which contains the encoded index.
// Returns error when the builder has no encoder or the encoder fails.
func (ib *IndexBuilder) encodeIndex(built *search_dto.BuiltIndex) ([]byte, error) {
	if ib.encoder == nil {
		return nil, errNoIndexEncoder
	}
	return ib.encoder.EncodeIndex(built)
}

// detectLanguage finds the language from content items.
//
// Takes items ([]collection_dto.ContentItem) which provides the content items to check
// for language metadata.
//
// Returns string which is the detected language name, or "english" by default.
func (*IndexBuilder) detectLanguage(items []collection_dto.ContentItem) string {
	if len(items) == 0 {
		return LanguageEnglish
	}

	if items[0].Metadata != nil {
		if lang, ok := items[0].Metadata["language"].(string); ok && lang != "" {
			return linguistics_domain.ValidateLanguage(lang)
		}

		if lang, ok := items[0].Metadata["lang"].(string); ok && lang != "" {
			return linguistics_domain.ValidateLanguage(lang)
		}

		if locale, ok := items[0].Metadata["locale"].(string); ok && locale != "" {
			if len(locale) >= 2 {
				langCode := locale[:2]
				return mapLanguageCode(langCode)
			}
		}
	}

	return LanguageEnglish
}

// createAnalysisConfig selects text analysis settings for the requested search mode.
//
// Takes mode (search_dto.SearchMode) which specifies the search mode for analysis.
// Takes config (IndexBuildConfig) which provides language and token settings.
//
// Returns linguistics_domain.AnalyserConfig which controls tokenisation and filtering.
func (*IndexBuilder) createAnalysisConfig(mode search_dto.SearchMode, config IndexBuildConfig) linguistics_domain.AnalyserConfig {
	return createAnalyserConfigFromSearchConfig(
		mode,
		config.Language,
		config.MinTokenLength,
		config.MaxTokenLength,
		config.StopWordsEnabled,
	)
}

// termInfo holds data about a search term during index building.
type termInfo struct {
	// postings maps document IDs to their posting data for this term.
	postings map[uint32]*posting

	// text is the search term, stemmed when using Smart mode.
	text string

	// original holds the normalised form before stemming, used only in Smart mode.
	original string

	// phonetic is the phonetic code for fuzzy matching, used in Smart mode only.
	phonetic string

	// idf is the inverse document frequency score for this term.
	idf float64

	// docCount is the number of documents that contain this term.
	docCount uint32
}

// posting represents a single term occurrence within a document during index building.
type posting struct {
	// documentID is the unique identifier of the document that contains this term.
	documentID uint32

	// termFrequency counts how many times the term appears in this document.
	termFrequency uint16

	// fieldID identifies which field in the document contains this posting.
	fieldID uint8
}

// docMetadata holds metadata for a document during index building.
type docMetadata struct {
	// route is the URL path to access this document's page.
	route string

	// slug is the lookup key of the document's collection item.
	slug string

	// documentID is the document's position in the index.
	documentID uint32

	// fieldLength is the total number of tokens across all fields in this document.
	fieldLength uint32
}

// indexTerms holds the built terms together with their texts in sorted order.
type indexTerms struct {
	// byText maps each term text to its data.
	byText map[string]*termInfo

	// sorted lists the term texts in lexical order.
	sorted []string
}

// skippedDocuments records the documents that had no searchable text.
type skippedDocuments struct {
	// examples holds the routes of the first skipped documents.
	examples []string

	// count is the number of skipped documents.
	count int
}

// record notes one skipped document, keeping its route as an example while there is room.
//
// Takes route (string) which is the skipped document's route.
func (s *skippedDocuments) record(route string) {
	s.count++
	if len(s.examples) < maxSkippedDocumentExamples {
		s.examples = append(s.examples, route)
	}
}

// buildInvertedIndex maps terms to the documents that contain them.
//
// Every item keeps its position as its document ID. An item without searchable text is
// indexed with no terms and reported in the returned skippedDocuments.
//
// Takes items ([]collection_dto.ContentItem) which contains the documents to index.
// Takes analyser (linguistics_domain.AnalyserPort) which provides text analysis for
// tokenisation.
//
// Returns map[string]*termInfo which maps terms to their frequency data.
// Returns []docMetadata which contains metadata for each indexed document.
// Returns skippedDocuments which records the items without searchable text.
// Returns error when the context is cancelled.
func (ib *IndexBuilder) buildInvertedIndex(
	ctx context.Context,
	items []collection_dto.ContentItem,
	analyser linguistics_domain.AnalyserPort,
) (map[string]*termInfo, []docMetadata, skippedDocuments, error) {
	index := make(map[string]*termInfo)
	docMeta := make([]docMetadata, len(items))
	var skipped skippedDocuments

	for documentID := range items {
		if ctx.Err() != nil {
			return nil, nil, skippedDocuments{}, context.Cause(ctx)
		}

		if err := ib.processDocument(documentID, &items[documentID], index, docMeta, analyser); err != nil {
			skipped.record(items[documentID].URL)
		}
	}

	return index, docMeta, skipped, nil
}

// processDocument prepares a single document for the search index.
//
// The document's metadata is recorded even when it has no searchable text, so its
// document ID always matches its position.
//
// Takes documentID (int) which is the unique number for this document.
// Takes item (*collection_dto.ContentItem) which holds the document content.
// Takes index (map[string]*termInfo) which stores the term data being built.
// Takes docMeta ([]docMetadata) which stores details about each document.
// Takes analyser (linguistics_domain.AnalyserPort) which tokenises the document text.
//
// Returns error which wraps errNoSearchableText when the item has no text to index.
func (ib *IndexBuilder) processDocument(
	documentID int,
	item *collection_dto.ContentItem,
	index map[string]*termInfo,
	docMeta []docMetadata,
	analyser linguistics_domain.AnalyserPort,
) error {
	docMeta[documentID] = docMetadata{
		documentID:  safeconv.IntToUint32(documentID),
		route:       item.URL,
		slug:        item.Slug,
		fieldLength: 0,
	}

	fields, err := ib.extractSearchableFields(item)
	if err != nil {
		return err
	}

	totalTokens, termCounts := ib.processDocumentFields(documentID, fields, index, analyser)
	docMeta[documentID].fieldLength = totalTokens

	for termKey, posting := range termCounts {
		index[termKey].postings[safeconv.IntToUint32(documentID)] = posting
	}
	return nil
}

// processDocumentFields processes all fields for a document.
//
// Takes documentID (int) which identifies the document being processed.
// Takes fields ([]fieldText) which contains the text fields to analyse.
// Takes index (map[string]*termInfo) which holds the term index to update.
// Takes analyser (linguistics_domain.AnalyserPort) which tokenises the field text.
//
// Returns uint32 which is the total token count across all fields.
// Returns map[string]*posting which contains term postings for the document.
func (ib *IndexBuilder) processDocumentFields(
	documentID int,
	fields []fieldText,
	index map[string]*termInfo,
	analyser linguistics_domain.AnalyserPort,
) (uint32, map[string]*posting) {
	var totalTokens uint32
	termCounts := make(map[string]*posting)

	for _, field := range fields {
		tokens := analyser.Analyse(field.text)
		totalTokens += safeconv.IntToUint32(len(tokens))

		for _, token := range tokens {
			ib.processToken(documentID, token, field.fieldID, index, termCounts, analyser)
		}
	}

	return totalTokens, termCounts
}

// processToken processes a single token and updates the index and term counts.
//
// Takes documentID (int) which identifies the document being indexed.
// Takes token (linguistics_domain.Token) which is the token to process.
// Takes fieldID (uint8) which identifies the field containing the token.
// Takes index (map[string]*termInfo) which is the global index to update.
// Takes termCounts (map[string]*posting) which tracks term frequencies per document.
// Takes analyser (linguistics_domain.AnalyserPort) which extracts token forms.
func (ib *IndexBuilder) processToken(
	documentID int,
	token linguistics_domain.Token,
	fieldID uint8,
	index map[string]*termInfo,
	termCounts map[string]*posting,
	analyser linguistics_domain.AnalyserPort,
) {
	termKey, originalForm, phoneticForm := ib.extractTokenKey(token, analyser)

	if existingPosting, exists := termCounts[termKey]; exists {
		if existingPosting.termFrequency < math.MaxUint16 {
			existingPosting.termFrequency++
		}
		return
	}
	termCounts[termKey] = &posting{
		documentID:    safeconv.IntToUint32(documentID),
		termFrequency: 1,
		fieldID:       fieldID,
	}
	ib.updateGlobalIndex(termKey, originalForm, phoneticForm, index)
}

// extractTokenKey finds the index key based on the analysis mode.
//
// Takes token (linguistics_domain.Token) which holds the processed token data.
// Takes analyser (linguistics_domain.AnalyserPort) which provides the analysis mode.
//
// Returns termKey (string) which is the key used for indexing.
// Returns original (string) which is the normalised form. Empty in basic mode.
// Returns phonetic (string) which is the sound-based form. Empty in basic mode.
func (*IndexBuilder) extractTokenKey(token linguistics_domain.Token, analyser linguistics_domain.AnalyserPort) (termKey, original, phonetic string) {
	if analyser.GetMode() == linguistics_domain.AnalysisModeSmart {
		return token.Stemmed, token.Normalised, token.Phonetic
	}
	return token.Normalised, "", ""
}

// updateGlobalIndex records the first occurrence of a term in a document.
//
// Takes termKey (string) which is the normalised lookup key.
// Takes originalForm (string) which is the term before stemming.
// Takes phoneticForm (string) which is the phonetic matching code.
// Takes index (map[string]*termInfo) which accumulates term metadata and document counts.
func (*IndexBuilder) updateGlobalIndex(
	termKey, originalForm, phoneticForm string,
	index map[string]*termInfo,
) {
	if term, exists := index[termKey]; exists {
		term.docCount++
		return
	}

	index[termKey] = &termInfo{
		text:     termKey,
		original: originalForm,
		phonetic: phoneticForm,
		postings: make(map[uint32]*posting),
		docCount: 1,
		idf:      0.0,
	}
}

// extractSearchableFields selects the title, body and excerpt for indexing.
//
// Plain content takes precedence over Markdown, and a description takes precedence
// over an excerpt.
//
// Takes item (*collection_dto.ContentItem) which supplies the content and metadata.
//
// Returns []fieldText which contains text segments with their source field IDs.
// Returns error which wraps errNoSearchableText when the item has no text.
func (ib *IndexBuilder) extractSearchableFields(item *collection_dto.ContentItem) ([]fieldText, error) {
	var fields []fieldText

	if item.Metadata != nil {
		if title := ib.getMetadataString(item.Metadata, "title", "Title"); title != "" {
			fields = append(fields, fieldText{
				text:    title,
				fieldID: fieldIDTitle,
			})
		}
	}

	var contentText string
	if item.PlainContent != "" {
		contentText = item.PlainContent
	} else if item.RawContent != "" {
		contentText = ib.stripMarkdown(item.RawContent)
	}

	if contentText != "" {
		fields = append(fields, fieldText{
			text:    contentText,
			fieldID: fieldIDContent,
		})
	}

	if item.Metadata != nil {
		if excerpt := ib.getMetadataString(item.Metadata, "description", "Description", "excerpt", "Excerpt"); excerpt != "" {
			fields = append(fields, fieldText{
				text:    excerpt,
				fieldID: fieldIDExcerpt,
			})
		}
	}

	if len(fields) == 0 {
		return nil, fmt.Errorf("%w for item %q", errNoSearchableText, item.URL)
	}

	return fields, nil
}

// getMetadataString retrieves a string value from metadata, checking multiple key
// variants.
//
// Takes metadata (map[string]any) which contains the metadata to search.
// Takes keys (...string) which specifies the key variants to check in order.
//
// Returns string which is the first non-empty value found, or empty string if none match.
func (*IndexBuilder) getMetadataString(metadata map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := metadata[key].(string); ok && value != "" {
			return value
		}
	}
	return ""
}

// stripMarkdown performs markdown stripping to extract plain text for indexing.
//
// Takes markdown (string) which is the raw markdown text to process.
//
// Returns string which is the plain text with markdown syntax removed.
func (*IndexBuilder) stripMarkdown(markdown string) string {
	markdown = stripFrontmatter(markdown)

	markdown = stripCodeBlocks(markdown)

	markdown = stripInlineCode(markdown)

	markdown = stripHTMLComments(markdown)

	markdown = stripMarkdownLinks(markdown)

	markdown = stripHeadingMarkers(markdown)

	markdown = stripHorizontalRules(markdown)

	return markdown
}

// calculateCorpusStats computes statistics across all documents.
//
// Takes docMeta ([]docMetadata) which contains metadata for all documents.
//
// Returns CorpusStats which holds the total document count and average field length.
func (*IndexBuilder) calculateCorpusStats(docMeta []docMetadata) CorpusStats {
	var totalLength uint64
	for _, meta := range docMeta {
		totalLength += uint64(meta.fieldLength)
	}

	avgLength := float32(0)
	if len(docMeta) > 0 {
		avgLength = float32(totalLength) / float32(len(docMeta))
	}

	return CorpusStats{
		TotalDocuments:     safeconv.IntToUint32(len(docMeta)),
		AverageFieldLength: avgLength,
		VocabSize:          0,
	}
}

// calculateIDF computes the inverse document frequency for each term.
//
// Takes index (map[string]*termInfo) which contains the terms to update.
// Takes totalDocuments (uint32) which is the total number of documents.
func (*IndexBuilder) calculateIDF(index map[string]*termInfo, totalDocuments uint32) {
	for _, term := range index {
		n := float64(totalDocuments)
		df := float64(term.docCount)
		term.idf = math.Log((n-df+idfSmoothing)/(df+idfSmoothing) + 1.0)
	}
}

// buildPhoneticMap creates a mapping from phonetic codes to term indices.
//
// Takes index (map[string]*termInfo) which provides the terms to process.
// Takes terms ([]string) which lists the vocabulary in sorted order.
//
// Returns map[string][]uint32 which maps each non-empty code to positions in terms.
func (*IndexBuilder) buildPhoneticMap(index map[string]*termInfo, terms []string) map[string][]uint32 {
	phoneticMap := make(map[string][]uint32)

	for termIndex, termText := range terms {
		term := index[termText]
		if term.phonetic != "" {
			phoneticMap[term.phonetic] = append(phoneticMap[term.phonetic], safeconv.IntToUint32(termIndex))
		}
	}

	return phoneticMap
}

// buildIndexDTO prepares a search index for encoding.
//
// Terms are sorted by text and postings by document ID. The phonetic map is kept only in
// Smart mode, sorted by code, and its term indices refer to positions in the sorted term
// list.
//
// Takes collectionName (string) which identifies the search collection.
// Takes mode (search_dto.SearchMode) which specifies the search mode.
// Takes terms (indexTerms) which holds the term data and the sorted term texts.
// Takes docMeta ([]docMetadata) which provides document metadata.
// Takes phoneticMap (map[string][]uint32) which maps phonetic codes to term indices.
// Takes corpusStats (CorpusStats) which provides corpus-level statistics.
// Takes config (IndexBuildConfig) which specifies index build settings.
//
// Returns search_dto.BuiltIndex which holds the complete index.
func buildIndexDTO(
	collectionName string,
	mode search_dto.SearchMode,
	terms indexTerms,
	docMeta []docMetadata,
	phoneticMap map[string][]uint32,
	corpusStats CorpusStats,
	config IndexBuildConfig,
) search_dto.BuiltIndex {
	return search_dto.BuiltIndex{
		CollectionName:     collectionName,
		Mode:               mode,
		Language:           config.Language,
		TotalDocuments:     corpusStats.TotalDocuments,
		AverageFieldLength: corpusStats.AverageFieldLength,
		VocabSize:          safeconv.IntToUint32(len(terms.sorted)),
		Terms:              convertTerms(terms.byText, terms.sorted),
		Documents:          convertDocuments(docMeta),
		PhoneticMap:        convertPhoneticMap(mode, phoneticMap),
		Params: search_dto.BuiltIndexParameters{
			BM25K1:           float32(config.BM25K1),
			BM25B:            float32(config.BM25B),
			MinTokenLength:   safeconv.IntToUint16(config.MinTokenLength),
			MaxTokenLength:   safeconv.IntToUint16(config.MaxTokenLength),
			StopWordsEnabled: config.StopWordsEnabled,
			FieldWeights: []float32{
				float32(config.FieldWeights["title"]),
				float32(config.FieldWeights["content"]),
				float32(config.FieldWeights["excerpt"]),
			},
		},
	}
}

// mapLanguageCode converts an ISO 639-1 language code to a Snowball stemmer language
// name.
//
// Takes code (string) which is the two-letter language code to convert.
//
// Returns string which is the Snowball language name, or English if the code is not
// supported.
func mapLanguageCode(code string) string {
	languageMap := map[string]string{
		"en": LanguageEnglish,
		"es": "spanish",
		"fr": "french",
		"ru": "russian",
		"sv": "swedish",
		"no": "norwegian",
		"nb": "norwegian",
		"nn": "norwegian",
		"hu": "hungarian",
	}

	if lang, ok := languageMap[code]; ok {
		return lang
	}

	return LanguageEnglish
}

// stripFrontmatter removes YAML frontmatter (--- ... ---) from the start of markdown
// content.
//
// Takes markdown (string) which is the raw markdown text to process.
//
// Returns string which is the markdown with frontmatter removed, or the original content
// if no valid frontmatter is found.
func stripFrontmatter(markdown string) string {
	if !strings.HasPrefix(markdown, "---") {
		return markdown
	}

	rest := markdown[frontmatterDelimiterLength:]
	_, after, found := strings.Cut(rest, "\n---")
	if !found {
		return markdown
	}

	return after
}

// stripCodeBlocks removes fenced code blocks (``` ... ```) from markdown text.
//
// Takes markdown (string) which is the input text that may contain code blocks.
//
// Returns string which is the text with all fenced code blocks removed.
func stripCodeBlocks(markdown string) string {
	result := strings.Builder{}
	inCodeBlock := false

	for line := range strings.SplitSeq(markdown, "\n") {
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "```") {
			inCodeBlock = !inCodeBlock
			continue
		}

		if inCodeBlock {
			continue
		}

		result.WriteString(line)
		result.WriteString("\n")
	}

	return result.String()
}

// stripInlineCode removes inline code from markdown text.
//
// Takes markdown (string) which is the text containing inline code blocks.
//
// Returns string which is the input with all backtick-wrapped code removed.
func stripInlineCode(markdown string) string {
	result := strings.Builder{}
	inCode := false

	for i := range len(markdown) {
		if markdown[i] == '`' {
			inCode = !inCode
			continue
		}

		if !inCode {
			_ = result.WriteByte(markdown[i])
		}
	}

	return result.String()
}

// stripHTMLComments removes HTML comments from markdown text.
//
// Takes markdown (string) which is the input text that may contain HTML comments in the
// form <!-- ... -->.
//
// Returns string which is the input with all HTML comments removed.
func stripHTMLComments(markdown string) string {
	for {
		start := strings.Index(markdown, "<!--")
		if start == -1 {
			break
		}

		end := strings.Index(markdown[start:], "-->")
		if end == -1 {
			break
		}

		markdown = markdown[:start] + markdown[start+end+htmlCommentEndLength:]
	}

	return markdown
}

// stripMarkdownLinks removes markdown link syntax while keeping the link text.
//
// Takes markdown (string) which is the input text containing markdown links.
//
// Returns string which is the text with link syntax removed but link text kept.
func stripMarkdownLinks(markdown string) string {
	result := strings.Builder{}
	i := 0

	for i < len(markdown) {
		if markdown[i] != '[' {
			_ = result.WriteByte(markdown[i])
			i++
			continue
		}

		advance := processMarkdownLink(markdown[i:], &result)
		i += advance
	}

	return result.String()
}

// processMarkdownLink handles a markdown link at position 0 of the input.
//
// Takes input (string) which contains text starting from a markdown link.
// Takes result (*strings.Builder) which receives the output text.
//
// Returns int which is the number of characters used from the input.
func processMarkdownLink(input string, result *strings.Builder) int {
	closeBracket := strings.Index(input, "]")
	if closeBracket == -1 {
		_ = result.WriteByte(input[0])
		return 1
	}

	linkText := input[1:closeBracket]
	afterBracket := closeBracket + 1

	if afterBracket < len(input) && input[afterBracket] == '(' {
		closeParen := strings.Index(input[afterBracket:], ")")
		if closeParen != -1 {
			result.WriteString(linkText)
			return afterBracket + closeParen + 1
		}
	}

	result.WriteString(input[:closeBracket+1])
	return closeBracket + 1
}

// stripHeadingMarkers removes heading markers (# ## ###) from each line but keeps the
// text.
//
// Takes markdown (string) which contains text with heading markers.
//
// Returns string which is the text with heading markers removed.
func stripHeadingMarkers(markdown string) string {
	lines := strings.Split(markdown, newlineChar)
	result := make([]string, len(lines))

	for i, line := range lines {
		result[i] = stripLineHeading(line)
	}

	return strings.Join(result, newlineChar)
}

// stripLineHeading removes heading markers from a single line.
//
// Takes line (string) which is the input line that may have heading markers.
//
// Returns string which is the line with any leading hash symbols removed.
func stripLineHeading(line string) string {
	trimmed := strings.TrimSpace(line)

	if !strings.HasPrefix(trimmed, "#") {
		return line
	}

	count := 0
	for _, character := range trimmed {
		if character != '#' {
			break
		}
		count++
	}

	if count > 0 && count < len(trimmed) {
		return strings.TrimSpace(trimmed[count:])
	}

	return line
}

// stripHorizontalRules removes horizontal rule lines from markdown text.
//
// Takes markdown (string) which contains the text to process.
//
// Returns string which is the input with all horizontal rule lines removed.
func stripHorizontalRules(markdown string) string {
	lines := strings.Split(markdown, newlineChar)
	result := make([]string, 0, len(lines))

	for _, line := range lines {
		if !isHorizontalRule(line) {
			result = append(result, line)
		}
	}

	return strings.Join(result, newlineChar)
}

// isHorizontalRule checks if a line is a Markdown horizontal rule.
//
// Takes line (string) which is the text line to check.
//
// Returns bool which is true if the line contains at least three dashes, asterisks, or
// underscores with no other characters.
func isHorizontalRule(line string) bool {
	trimmed := strings.TrimSpace(line)

	if len(trimmed) < minHorizontalRuleLength {
		return false
	}

	allDashes := strings.Trim(trimmed, "-") == ""
	allAsterisks := strings.Trim(trimmed, "*") == ""
	allUnderscores := strings.Trim(trimmed, "_") == ""

	return allDashes || allAsterisks || allUnderscores
}

// sortedTermKeys returns the keys from the term index in alphabetical order.
//
// Takes index (map[string]*termInfo) which contains the term entries.
//
// Returns []string which contains the sorted keys.
func sortedTermKeys(index map[string]*termInfo) []string {
	return slices.Sorted(maps.Keys(index))
}

// convertTerms prepares vocabulary entries in the supplied order.
//
// Takes index (map[string]*termInfo) which maps term text to its details.
// Takes termTexts ([]string) which lists the terms to convert.
//
// Returns []search_dto.BuiltTerm which holds the converted terms.
func convertTerms(index map[string]*termInfo, termTexts []string) []search_dto.BuiltTerm {
	terms := make([]search_dto.BuiltTerm, len(termTexts))

	for i, termText := range termTexts {
		terms[i] = convertTerm(index[termText])
	}

	return terms
}

// convertTerm sorts a term's postings by document ID and rounds its IDF to float32.
//
// Takes term (*termInfo) which holds the term data to convert.
//
// Returns search_dto.BuiltTerm which holds the term and its sorted postings.
func convertTerm(term *termInfo) search_dto.BuiltTerm {
	postingsList := sortedPostings(term.postings)
	postings := make([]search_dto.BuiltPosting, len(postingsList))

	for j, p := range postingsList {
		postings[j] = search_dto.BuiltPosting{
			DocumentID:    p.documentID,
			TermFrequency: p.termFrequency,
			FieldID:       p.fieldID,
		}
	}

	return search_dto.BuiltTerm{
		Text:     term.text,
		Original: term.original,
		Phonetic: term.phonetic,
		IDF:      float32(term.idf),
		Postings: postings,
	}
}

// sortedPostings returns postings sorted by document ID.
//
// Takes postings (map[uint32]*posting) which maps document IDs to their posting entries.
//
// Returns []*posting which contains the postings in ascending order by document ID.
func sortedPostings(postings map[uint32]*posting) []*posting {
	postingsList := make([]*posting, 0, len(postings))
	for _, p := range postings {
		postingsList = append(postingsList, p)
	}
	slices.SortFunc(postingsList, func(a, b *posting) int {
		return cmp.Compare(a.documentID, b.documentID)
	})
	return postingsList
}

// convertDocuments copies document metadata in input order.
//
// Takes docMeta ([]docMetadata) which contains the metadata to convert.
//
// Returns []search_dto.BuiltDocument which holds the metadata in document ID order.
func convertDocuments(docMeta []docMetadata) []search_dto.BuiltDocument {
	documents := make([]search_dto.BuiltDocument, len(docMeta))
	for i, document := range docMeta {
		documents[i] = search_dto.BuiltDocument{
			Route:       document.route,
			Slug:        document.slug,
			FieldLength: document.fieldLength,
		}
	}
	return documents
}

// convertPhoneticMap sorts Smart mode phonetic mappings by code.
//
// Takes mode (search_dto.SearchMode) which specifies the search mode.
// Takes phoneticMap (map[string][]uint32) which maps phonetic codes to term indices.
//
// Returns []search_dto.BuiltPhoneticMapping which shares term indices with phoneticMap,
// or nil for an empty map or a mode other than Smart.
func convertPhoneticMap(mode search_dto.SearchMode, phoneticMap map[string][]uint32) []search_dto.BuiltPhoneticMapping {
	if mode != search_dto.SearchModeSmart || len(phoneticMap) == 0 {
		return nil
	}

	codes := slices.Sorted(maps.Keys(phoneticMap))

	mappings := make([]search_dto.BuiltPhoneticMapping, len(codes))
	for i, code := range codes {
		mappings[i] = search_dto.BuiltPhoneticMapping{
			Code:        code,
			TermIndices: phoneticMap[code],
		}
	}

	return mappings
}

// reportSkippedDocuments logs one warning summarising the documents indexed without
// searchable text.
//
// Takes collectionName (string) which identifies the collection being indexed.
// Takes skipped (skippedDocuments) which records the skipped documents.
func reportSkippedDocuments(ctx context.Context, collectionName string, skipped skippedDocuments) {
	if skipped.count == 0 {
		return
	}
	ctx, l := logger_domain.From(ctx, log)
	l.Warn(ctx, "Indexed documents without searchable text",
		logger_domain.String("collection", collectionName),
		logger_domain.Int("skipped_count", skipped.count),
		logger_domain.Strings("examples", skipped.examples))
}
