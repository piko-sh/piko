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
	"context"

	"piko.sh/piko/internal/collection/collection_dto"
	"piko.sh/piko/internal/linguistics/linguistics_domain"
	"piko.sh/piko/internal/search/search_dto"
)

var (
	CompareQueryResults = compareQueryResults
)

type PreparedIndex struct {
	index          map[string]*termInfo
	phoneticMap    map[string][]uint32
	collectionName string
	docMeta        []docMetadata
	config         IndexBuildConfig
	corpusStats    CorpusStats
	mode           search_dto.SearchMode
}

func PrepareIndex(ctx context.Context, collectionName string, items []collection_dto.ContentItem, mode search_dto.SearchMode, config IndexBuildConfig) (*PreparedIndex, error) {
	builder := NewIndexBuilder(nil)
	if config.Language == "" {
		config.Language = builder.detectLanguage(items)
	}
	stemmer := linguistics_domain.CreateStemmer(config.Language)
	analyser := linguistics_domain.NewAnalyser(builder.createAnalysisConfig(mode, config), linguistics_domain.WithStemmer(stemmer))
	index, docMeta, _, err := builder.buildInvertedIndex(ctx, items, analyser)
	if err != nil {
		return nil, err
	}
	stats := builder.calculateCorpusStats(docMeta)
	builder.calculateIDF(index, stats.TotalDocuments)
	var phoneticMap map[string][]uint32
	if mode == search_dto.SearchModeSmart {
		phoneticMap = builder.buildPhoneticMap(index, sortedTermKeys(index))
	}
	return &PreparedIndex{
		index:          index,
		phoneticMap:    phoneticMap,
		collectionName: collectionName,
		docMeta:        docMeta,
		config:         config,
		corpusStats:    stats,
		mode:           mode,
	}, nil
}

func (p *PreparedIndex) Encode(builder *IndexBuilder) ([]byte, error) {
	built := buildIndexDTO(p.collectionName, p.mode, indexTerms{byText: p.index, sorted: sortedTermKeys(p.index)}, p.docMeta, p.phoneticMap, p.corpusStats, p.config)
	return builder.encodeIndex(&built)
}

var (
	RankAndPage      = rankAndPage
	CancellableTerms = cancellableTerms
)
