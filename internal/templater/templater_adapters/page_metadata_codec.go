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

package templater_adapters

import (
	"fmt"
	"time"

	"piko.sh/periwinkle/wire"
	"piko.sh/piko/internal/pagecontract/pagecontract_dto"
	"piko.sh/piko/internal/pwkframe"
	"piko.sh/piko/internal/templater/templater_dto"
	"piko.sh/piko/internal/templater/templater_schema/page_metadata_pwk"
	"piko.sh/safeconv"
)

const (
	// DefaultMaxPageMetadataBytes is the largest cached page metadata frame accepted by
	// default, 16 MiB.
	DefaultMaxPageMetadataBytes int64 = 16 << 20
)

var (
	// pageMetadataDefault holds the limits registered for page metadata frames.
	pageMetadataDefault = pwkframe.NewRootDefault(page_metadata_pwk.SetPageMetadataDefaultLimits, func() *wire.VerifyLimits {
		return pageMetadataLimits(FrameLimits{})
	})
)

// FrameLimits bounds the render metadata frames cached with page trees.
type FrameLimits struct {
	// MaxPageMetadataBytes caps the cached render metadata of one page. Zero or negative
	// uses the default.
	MaxPageMetadataBytes int64
}

// ConfigureFrameLimits registers the verification limits of page metadata frames.
//
// The metadata frame travels inside the checksummed template frame, so it carries no
// checksum of its own. The schema fingerprint must still match exactly, so metadata
// written by another build reads as a cache miss. The default limits apply on first use
// when nothing calls it.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
func ConfigureFrameLimits(limits FrameLimits) {
	pageMetadataDefault.Set(pageMetadataLimits(limits))
}

// PageMetadataFrameLimits returns a copy of the limits registered for page metadata
// frames.
//
// Takes options (...wire.VerifyOption) which change the copy.
//
// Returns *wire.VerifyLimits which is the caller's own copy.
func PageMetadataFrameLimits(options ...wire.VerifyOption) *wire.VerifyLimits {
	return pageMetadataDefault.Limits(options...)
}

// pageMetadataLimits returns the verification limits of page metadata frames.
//
// Takes limits (FrameLimits) whose zero or negative fields use the defaults.
//
// Returns *wire.VerifyLimits which requires the exact schema and no checksum.
func pageMetadataLimits(limits FrameLimits) *wire.VerifyLimits {
	maxBytes := DefaultMaxPageMetadataBytes
	if limits.MaxPageMetadataBytes > 0 {
		maxBytes = limits.MaxPageMetadataBytes
	}
	return pwkframe.CacheLimits(
		wire.WithMaxBytes(safeconv.Int64ToUint64(maxBytes)),
		wire.WithRequireChecksum(false),
		wire.WithVerifyChecksum(false),
	)
}

// encodePageMetadata turns render metadata into a frame.
//
// The encoder checks the frame against the limits registered for readers.
//
// Takes metadata (*templater_dto.InternalMetadata) which is the metadata to store.
//
// Returns []byte which is the encoded frame.
// Returns error when the metadata breaks the registered limits.
func encodePageMetadata(metadata *templater_dto.InternalMetadata) ([]byte, error) {
	pageMetadataDefault.Ensure()
	record := toPageMetadataRecord(metadata)
	encoded, err := page_metadata_pwk.EncodePageMetadata(nil, &record, wire.WithChecksum(false))
	if err != nil {
		return nil, fmt.Errorf("encoding page metadata: %w", err)
	}
	return encoded, nil
}

// decodePageMetadata opens a metadata frame and copies it into render metadata.
//
// Strings borrow data, which the cache never changes once written.
//
// Takes data ([]byte) which is the encoded frame.
//
// Returns templater_dto.InternalMetadata which holds the decoded metadata.
// Returns error when the frame fails verification or was written for another schema.
func decodePageMetadata(data []byte) (templater_dto.InternalMetadata, error) {
	pageMetadataDefault.Ensure()
	view, err := page_metadata_pwk.OpenPageMetadata(data, nil)
	if err != nil {
		return templater_dto.InternalMetadata{}, fmt.Errorf("opening page metadata: %w", err)
	}
	return fromPageMetadataView(&view), nil
}

// toPageMetadataRecord copies render metadata into its schema record.
//
// Takes metadata (*templater_dto.InternalMetadata) which is the source.
//
// Returns page_metadata_pwk.PageMetadata which is the record to encode.
func toPageMetadataRecord(metadata *templater_dto.InternalMetadata) page_metadata_pwk.PageMetadata {
	scripts := make([]page_metadata_pwk.JSScript, len(metadata.JSScriptMetas))
	for index, script := range metadata.JSScriptMetas {
		scripts[index] = page_metadata_pwk.JSScript{URL: script.URL, PartialName: script.PartialName, SRIHash: script.SRIHash}
	}
	assets := make([]page_metadata_pwk.AssetReference, len(metadata.AssetRefs))
	for index, asset := range metadata.AssetRefs {
		assets[index] = page_metadata_pwk.AssetReference{Kind: asset.Kind, Path: asset.Path}
	}
	policy := metadata.CachePolicy
	return page_metadata_pwk.PageMetadata{
		CachePolicy: &page_metadata_pwk.CachePolicy{
			Key:            policy.Key,
			MaxAgeSeconds:  int64(policy.MaxAgeSeconds),
			Enabled:        policy.Enabled,
			OnRender:       policy.OnRender,
			Static:         policy.Static,
			MustRevalidate: policy.MustRevalidate,
			NoStore:        policy.NoStore,
		},
		Head:             toHeadRecord(&metadata.Metadata),
		JSScripts:        scripts,
		AssetReferences:  assets,
		CustomTags:       metadata.CustomTags,
		SupportedLocales: metadata.SupportedLocales,
		UsesCaptcha:      metadata.UsesCaptcha,
	}
}

// toHeadRecord copies document metadata into its schema record.
//
// Takes head (*templater_dto.Metadata) which is the source.
//
// Returns *page_metadata_pwk.Head which is the record to encode.
func toHeadRecord(head *templater_dto.Metadata) *page_metadata_pwk.Head {
	links := make([]page_metadata_pwk.AlternateLink, len(head.AlternateLinks))
	for index, link := range head.AlternateLinks {
		links[index] = page_metadata_pwk.AlternateLink{Attributes: link}
	}
	record := &page_metadata_pwk.Head{
		Language:             head.Language,
		Title:                head.Title,
		RobotsRule:           head.RobotsRule,
		ServerRedirect:       head.ServerRedirect,
		ClientRedirect:       head.ClientRedirect,
		StatusText:           head.StatusText,
		CacheKey:             head.CacheKey,
		Keywords:             head.Keywords,
		CanonicalURL:         head.CanonicalURL,
		Description:          head.Description,
		OGTags:               ogTagsToRecords(head.OGTags),
		AlternateLinks:       links,
		MetaTags:             metaTagsToRecords(head.MetaTags),
		TwitterCards:         metaTagsToRecords(head.TwitterCards),
		StructuredData:       head.StructuredData,
		LastModifiedUnixNano: 0,
		RedirectStatus:       safeconv.IntToInt32(head.RedirectStatus),
		Status:               safeconv.IntToInt32(head.Status),
		HasLastModified:      head.LastModified != nil,
	}
	if head.LastModified != nil {
		record.LastModifiedUnixNano = head.LastModified.UnixNano()
	}
	return record
}

// fromPageMetadataView copies a verified metadata frame into render metadata.
//
// Takes view (*page_metadata_pwk.PageMetadataView) which is the verified frame.
//
// Returns templater_dto.InternalMetadata which holds the metadata.
func fromPageMetadataView(view *page_metadata_pwk.PageMetadataView) templater_dto.InternalMetadata {
	var scripts []templater_dto.JSScriptMeta
	if count := view.JSScriptsLen(); count > 0 {
		scripts = make([]templater_dto.JSScriptMeta, count)
		for index := range count {
			script := view.JSScriptsAt(index)
			scripts[index] = templater_dto.JSScriptMeta{
				URL:         script.URLPinned(),
				PartialName: script.PartialNamePinned(),
				SRIHash:     script.SRIHashPinned(),
			}
		}
	}
	var assets []pagecontract_dto.AssetRef
	if count := view.AssetReferencesLen(); count > 0 {
		assets = make([]pagecontract_dto.AssetRef, count)
		for index := range count {
			asset := view.AssetReferencesAt(index)
			assets[index] = pagecontract_dto.AssetRef{Kind: asset.KindPinned(), Path: asset.PathPinned()}
		}
	}
	policy := view.CachePolicy()
	return templater_dto.InternalMetadata{
		RenderError:      nil,
		JSScriptMetas:    scripts,
		AssetRefs:        assets,
		CustomTags:       pwkframe.ReadStrings(view.CustomTagsLen(), view.CustomTagsPinnedAt),
		SupportedLocales: pwkframe.ReadStrings(view.SupportedLocalesLen(), view.SupportedLocalesPinnedAt),
		CachePolicy: templater_dto.CachePolicy{
			Key:            policy.KeyPinned(),
			MaxAgeSeconds:  int(policy.MaxAgeSeconds()),
			Enabled:        policy.Enabled(),
			OnRender:       policy.OnRender(),
			Static:         policy.Static(),
			MustRevalidate: policy.MustRevalidate(),
			NoStore:        policy.NoStore(),
		},
		Metadata:    fromHeadView(view.Head()),
		UsesCaptcha: view.UsesCaptcha(),
	}
}

// fromHeadView copies a verified head record into document metadata.
//
// Takes head (page_metadata_pwk.HeadView) which is the verified record.
//
// Returns templater_dto.Metadata which holds the document metadata.
func fromHeadView(head page_metadata_pwk.HeadView) templater_dto.Metadata {
	metadata := templater_dto.Metadata{
		LastModified:   nil,
		Language:       head.LanguagePinned(),
		Title:          head.TitlePinned(),
		RobotsRule:     head.RobotsRulePinned(),
		ServerRedirect: head.ServerRedirectPinned(),
		ClientRedirect: head.ClientRedirectPinned(),
		StatusText:     head.StatusTextPinned(),
		CacheKey:       head.CacheKeyPinned(),
		Keywords:       head.KeywordsPinned(),
		CanonicalURL:   head.CanonicalURLPinned(),
		Description:    head.DescriptionPinned(),
		OGTags:         nil,
		AlternateLinks: alternateLinksFromView(head),
		MetaTags:       metaTagsFromView(head.MetaTagsLen(), head.MetaTagsAt),
		TwitterCards:   metaTagsFromView(head.TwitterCardsLen(), head.TwitterCardsAt),
		StructuredData: pwkframe.ReadStrings(head.StructuredDataLen(), head.StructuredDataPinnedAt),
		RedirectStatus: int(head.RedirectStatus()),
		Status:         int(head.Status()),
	}
	if count := head.OGTagsLen(); count > 0 {
		metadata.OGTags = make([]templater_dto.OGTag, count)
		for index := range count {
			tag := head.OGTagsAt(index)
			metadata.OGTags[index] = templater_dto.OGTag{Property: tag.NamePinned(), Content: tag.ContentPinned()}
		}
	}
	if head.HasLastModified() {
		metadata.LastModified = new(time.Unix(0, head.LastModifiedUnixNano()).UTC())
	}
	return metadata
}

// alternateLinksFromView copies the alternate links of a verified head record.
//
// Takes head (page_metadata_pwk.HeadView) which is the verified record.
//
// Returns []map[string]string which holds the links, or nil when there are none.
func alternateLinksFromView(head page_metadata_pwk.HeadView) []map[string]string {
	count := head.AlternateLinksLen()
	if count == 0 {
		return nil
	}
	links := make([]map[string]string, count)
	for index := range count {
		link := head.AlternateLinksAt(index)
		attributes := make(map[string]string, link.AttributesLen())
		for attribute := range link.AttributesLen() {
			attributes[link.AttributesKeyPinnedAt(attribute)] = link.AttributesValuePinnedAt(attribute)
		}
		links[index] = attributes
	}
	return links
}

// metaTagsFromView copies meta tags from a verified record list.
//
// Takes count (int) which is the number of tags.
// Takes at (func(int) page_metadata_pwk.NameContentView) which reads one tag.
//
// Returns []templater_dto.MetaTag which holds the tags, or nil when there are none.
func metaTagsFromView(count int, at func(int) page_metadata_pwk.NameContentView) []templater_dto.MetaTag {
	if count == 0 {
		return nil
	}
	tags := make([]templater_dto.MetaTag, count)
	for index := range count {
		tag := at(index)
		tags[index] = templater_dto.MetaTag{Name: tag.NamePinned(), Content: tag.ContentPinned()}
	}
	return tags
}

// ogTagsToRecords copies Open Graph tags into schema records.
//
// Takes tags ([]templater_dto.OGTag) which are the tags.
//
// Returns []page_metadata_pwk.NameContent which holds the records.
func ogTagsToRecords(tags []templater_dto.OGTag) []page_metadata_pwk.NameContent {
	records := make([]page_metadata_pwk.NameContent, len(tags))
	for index, tag := range tags {
		records[index] = page_metadata_pwk.NameContent{Name: tag.Property, Content: tag.Content}
	}
	return records
}

// metaTagsToRecords copies meta tags into schema records.
//
// Takes tags ([]templater_dto.MetaTag) which are the tags.
//
// Returns []page_metadata_pwk.NameContent which holds the records.
func metaTagsToRecords(tags []templater_dto.MetaTag) []page_metadata_pwk.NameContent {
	records := make([]page_metadata_pwk.NameContent, len(tags))
	for index, tag := range tags {
		records[index] = page_metadata_pwk.NameContent{Name: tag.Name, Content: tag.Content}
	}
	return records
}
