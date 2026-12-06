---
title: Linguistics API
description: Tokenisation, normalisation, stemming, phonetic encoding, and fuzzy matching for text analysis.
nav:
  sidebar:
    section: "reference"
    subsection: "utilities"
    order: 250
---

# Linguistics API

Use `wdk/linguistics` to tokenise, stem, encode or compare text. Language-specific packages support Dutch, English, French, German, Hungarian, Norwegian, Russian, Spanish and Swedish.

## Analyser

```go
func DefaultConfig() AnalyserConfig
func DefaultConfigForLanguage(language string) AnalyserConfig
func NewAnalyser(config AnalyserConfig, opts ...Option) *Analyser
func NewTokeniser(config AnalyserConfig) *Tokeniser
func NewNormaliser(preserveCase bool) *Normaliser
func NewPhoneticEncoder(maxLength int) *PhoneticEncoder
```

## Options

Each option replaces one part of an analyser or sets its language:

```go
func WithStemmer(s StemmerPort) Option
func WithTokeniser(t TokeniserPort) Option
func WithPhoneticEncoder(p PhoneticEncoderPort) Option
func WithStopWordsProvider(p StopWordsProviderPort) Option
func WithLanguage(language string) Option
```

## Factories

```go
func RegisterStemmerFactory(language string, factory func() (StemmerPort, error))
func RegisterPhoneticEncoderFactory(language string, factory func() (PhoneticEncoderPort, error))
func RegisterStopWordsProviderFactory(name string, factory func() (StopWordsProviderPort, error))
func CreateStemmer(language string) StemmerPort
func CreatePhoneticEncoder(language string) PhoneticEncoderPort
func CreateStopWordsProvider(name string) StopWordsProviderPort
func SupportedLanguages() []string
func ValidateLanguage(language string) string
func DefaultStopWords(language string) map[string]bool
func RegisteredStemmerFactories() []string
func RegisteredPhoneticEncoderFactories() []string
func RegisteredStopWordsProviderFactories() []string
```

`DefaultStopWords` returns the built-in stop word set for a language. `RegisteredStemmerFactories`, `RegisteredPhoneticEncoderFactories` and `RegisteredStopWordsProviderFactories` list the languages or names that are currently registered.

The no-op variants, `NewNoOpStemmer`, `NewNoOpPhoneticEncoder` and `NewNoOpStopWordsProvider`, fill a slot in a pipeline without changing the text.

## String similarity

```go
func Jaro(a, b string) float64
func JaroWinkler(a, b string, boostThreshold float64, prefixSize int) float64
func FuzzyMatch(text, pattern string, threshold float64, caseSensitive bool) (bool, float64)
func SoundexEncode(word string) string
```

## Constants

The package defines these constants:

| Group | Values |
|---|---|
| Languages | `LanguageEnglish`, `LanguageDutch`, `LanguageGerman`, `LanguageSpanish`, `LanguageFrench`, `LanguageRussian`, `LanguageSwedish`, `LanguageNorwegian`, `LanguageHungarian` |
| Modes | `AnalysisModeBasic`, `AnalysisModeFast`, `AnalysisModeSmart` |
| Defaults | `DefaultMinTokenLength`, `DefaultMaxTokenLength`, `DefaultPhoneticCodeLength` |

## Sub-packages

Per-language backends ship as five series, one for each capability. An application imports only the series and languages it uses, and each blank import registers its factories on `init`:

| Series | Purpose | Example import |
|---|---|---|
| `linguistics_language_<lang>` | Bundle that wires up the language's stemmer, phonetic encoder and stop words for use with `DefaultConfigForLanguage`. | `_ "piko.sh/piko/wdk/linguistics/linguistics_language_english"` |
| `linguistics_stemmer_<lang>` | Standalone stemmer. | `_ "piko.sh/piko/wdk/linguistics/linguistics_stemmer_french"` |
| `linguistics_phonetic_<lang>` | Standalone phonetic encoder. | `_ "piko.sh/piko/wdk/linguistics/linguistics_phonetic_german"` |
| `linguistics_stopwords_<lang>` | Standalone stop-words provider. | `_ "piko.sh/piko/wdk/linguistics/linguistics_stopwords_spanish"` |
| `linguistics_bigrams_<lang>` | Character-bigram frequencies for gibberish detection. | `_ "piko.sh/piko/wdk/linguistics/linguistics_bigrams_english"` |

Each of the first four series ships ten variants, which are Dutch, English, French, German, Hungarian, Norwegian, Russian, Spanish and Swedish, plus a `_mock` variant for testing. The bigram series covers the same nine languages and has no mock. The bundled `linguistics_language_<lang>` pulls in the matching stemmer, phonetic and stop-words registrations together, while the standalone series suit an application that needs only one capability or wants to swap implementations independently.

## See also

- [Cache API reference](cache-api.md) for how search uses these analysers.
