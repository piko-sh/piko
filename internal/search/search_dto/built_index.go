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

package search_dto

// BuiltIndex holds a completed search index ready for binary encoding.
type BuiltIndex struct {
	// CollectionName is the name of the indexed collection.
	CollectionName string

	// Language is the stemmer language the index was built with, such as english.
	Language string

	// Terms holds the indexed terms sorted by text.
	Terms []BuiltTerm

	// Documents holds the metadata of each indexed document, indexed by document ID.
	Documents []BuiltDocument

	// PhoneticMap holds Smart mode term positions sorted by phonetic code.
	PhoneticMap []BuiltPhoneticMapping

	// Params holds the settings the index was built with.
	Params BuiltIndexParameters

	// TotalDocuments is the number of indexed documents.
	TotalDocuments uint32

	// AverageFieldLength is the mean document length in tokens.
	AverageFieldLength float32

	// VocabSize is the number of unique terms.
	VocabSize uint32

	// Mode is the search mode the index was built with.
	Mode SearchMode
}

// BuiltTerm is one vocabulary entry with its postings.
type BuiltTerm struct {
	// Text is the term, stemmed in Smart mode.
	Text string

	// Original holds the normalised term before stemming in Smart mode.
	Original string

	// Phonetic holds the term's phonetic code in Smart mode.
	Phonetic string

	// Postings lists the documents containing the term, sorted by document ID.
	Postings []BuiltPosting

	// IDF is the inverse document frequency of the term.
	IDF float32
}

// BuiltPosting records how often a term occurs in one document.
type BuiltPosting struct {
	// DocumentID is the position of the document in BuiltIndex.Documents.
	DocumentID uint32

	// TermFrequency is the number of times the term occurs in the document.
	TermFrequency uint16

	// FieldID identifies the field the term was first found in.
	FieldID uint8
}

// BuiltDocument holds the scoring metadata of one indexed document.
type BuiltDocument struct {
	// Route is the URL path of the document.
	Route string

	// Slug is the lookup key of the document's collection item.
	Slug string

	// FieldLength is the number of tokens in the document.
	FieldLength uint32
}

// BuiltPhoneticMapping maps a phonetic code to the terms that share it.
type BuiltPhoneticMapping struct {
	// Code is the phonetic code.
	Code string

	// TermIndices holds positions in BuiltIndex.Terms.
	TermIndices []uint32
}

// BuiltIndexParameters holds the settings an index was built with.
type BuiltIndexParameters struct {
	// FieldWeights holds the title, content and excerpt weights in that order.
	FieldWeights []float32

	// BM25K1 is the BM25 term frequency saturation parameter.
	BM25K1 float32

	// BM25B is the BM25 length normalisation parameter.
	BM25B float32

	// MinTokenLength is the shortest token kept by the indexer.
	MinTokenLength uint16

	// MaxTokenLength is the longest token kept by the indexer.
	MaxTokenLength uint16

	// StopWordsEnabled reports whether stop words were removed.
	StopWordsEnabled bool
}
