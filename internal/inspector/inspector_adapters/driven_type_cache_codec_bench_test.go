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

//go:build bench

package inspector_adapters

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"piko.sh/piko/internal/inspector/inspector_dto"
	"piko.sh/piko/internal/inspector/inspector_schema/type_data_pwk"
)

type typeCacheBenchFixture struct {
	typeData    *inspector_dto.TypeData
	name        string
	packagePath string
	typeName    string
}

func typeCacheBenchFixtures(b *testing.B) []typeCacheBenchFixture {
	b.Helper()
	loaded := loadTypeCacheBenchFixtures(b)
	fixtures := make([]typeCacheBenchFixture, 0, len(loaded))
	for _, name := range slices.Sorted(maps.Keys(loaded)) {
		typeData := loaded[name]
		packagePath, typeName := pickBenchLookupTarget(typeData)
		fixtures = append(fixtures, typeCacheBenchFixture{typeData: typeData, name: name, packagePath: packagePath, typeName: typeName})
	}
	return fixtures
}

func pickBenchLookupTarget(typeData *inspector_dto.TypeData) (string, string) {
	var bestPath, bestType string
	bestCount := -1
	for _, packagePath := range slices.Sorted(maps.Keys(typeData.Packages)) {
		pkg := typeData.Packages[packagePath]
		if len(pkg.NamedTypes) > bestCount {
			bestCount = len(pkg.NamedTypes)
			bestPath = packagePath
			names := slices.Sorted(maps.Keys(pkg.NamedTypes))
			bestType = names[len(names)/2]
		}
	}
	return bestPath, bestType
}

func BenchmarkTypeCacheCodec(b *testing.B) {
	for _, compress := range []bool{true, false} {
		benchmarkTypeCacheCodec(b, testFileCodec(b, compress), fmt.Sprintf("compress=%v/", compress))
	}
}

func benchmarkTypeCacheCodec(b *testing.B, codec *typeCacheFileCodec, prefix string) {
	for _, fixture := range typeCacheBenchFixtures(b) {
		entry := inspector_dto.TypeCacheEntry{TypeData: fixture.typeData, ModuleRoot: "/bench/module", StoreKey: "abcdef", EncoderVersion: 1}
		file := benchEncodeCacheFile(b, codec, entry)
		bundle := benchEncodeBundle(b, fixture.typeData)

		b.Run(prefix+"EncodeFile/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ReportMetric(float64(len(file)), "file-bytes")
			for b.Loop() {
				_ = benchEncodeCacheFile(b, codec, entry)
			}
		})
		b.Run(prefix+"EncodeBundle/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.ReportMetric(float64(len(bundle)), "bundle-bytes")
			for b.Loop() {
				_ = benchEncodeBundle(b, fixture.typeData)
			}
		})
		b.Run(prefix+"DecodeFile/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(file)))
			for b.Loop() {
				if _, err := benchDecodeCacheFile(codec, file); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(prefix+"DecodeBundle/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(bundle)))
			for b.Loop() {
				if _, err := benchDecodeBundle(bundle); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(prefix+"VerifyFile/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(file)))
			for b.Loop() {
				if err := benchVerifyCacheFile(codec, file); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(prefix+"ColdLookup/"+fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				namedType, err := benchColdLookup(codec, file, fixture.packagePath, fixture.typeName)
				if err != nil || namedType == nil || namedType.Name != fixture.typeName {
					b.Fatalf("lookup %s.%s: %v %v", fixture.packagePath, fixture.typeName, namedType, err)
				}
			}
		})
	}
}

func loadTypeCacheBenchFixtures(b *testing.B) map[string]*inspector_dto.TypeData {
	b.Helper()
	fixtures := make(map[string]*inspector_dto.TypeData)
	for name, environment := range map[string]string{"stdlib": "TYPE_CACHE_BENCH_STDLIB", "segment": "TYPE_CACHE_BENCH_SEGMENT"} {
		path := os.Getenv(environment)
		if path == "" && name == "stdlib" {
			path = "../../wasm/wasm_data/stdlib.bin"
		}
		if path == "" {
			continue
		}
		frame, err := os.ReadFile(path)
		require.NoError(b, err)
		typeData, err := DecodeTypeData(frame)
		require.NoError(b, err)
		fixtures[name] = typeData
	}
	return fixtures
}

func benchEncodeCacheFile(b *testing.B, codec *typeCacheFileCodec, entry inspector_dto.TypeCacheEntry) []byte {
	b.Helper()
	file, err := codec.encode(entry, 1)
	require.NoError(b, err)
	return file
}

func benchEncodeBundle(b *testing.B, typeData *inspector_dto.TypeData) []byte {
	b.Helper()
	bundle, err := EncodeTypeData(typeData)
	require.NoError(b, err)
	return bundle
}

func benchDecodeCacheFile(codec *typeCacheFileCodec, file []byte) (*inspector_dto.TypeCacheEntry, error) {
	entry, _, err := codec.decode(file)
	return entry, err
}

func benchDecodeBundle(bundle []byte) (*inspector_dto.TypeData, error) {
	return DecodeTypeData(bundle)
}

func benchVerifyCacheFile(codec *typeCacheFileCodec, file []byte) error {
	_, frame, err := codec.split(file)
	if err != nil {
		return err
	}
	return type_data_pwk.VerifyTypeData(frame, nil)
}

func benchColdLookup(codec *typeCacheFileCodec, file []byte, packagePath, typeName string) (*inspector_dto.Type, error) {
	_, frame, err := codec.split(file)
	if err != nil {
		return nil, err
	}
	view, err := type_data_pwk.OpenTypeData(frame, nil)
	if err != nil {
		return nil, err
	}
	pkg, found := view.FindPackages(packagePath)
	if !found {
		return nil, errors.New("package not found")
	}
	typeView, found := pkg.FindNamedTypes(typeName)
	if !found {
		return nil, errors.New("type not found")
	}
	decoder := newTypeDataDecoder(typeDataCounts{})
	return decoder.namedType(typeView), nil
}
