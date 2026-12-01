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

package lifecycle_domain

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"piko.sh/piko/internal/annotator/annotator_dto"
	"piko.sh/piko/internal/assetprofile/assetprofile_domain"
	"piko.sh/piko/internal/ast/ast_domain"
	"piko.sh/piko/internal/capabilities/capabilities_dto"
	"piko.sh/piko/internal/config"
	"piko.sh/piko/internal/logger/logger_domain"
	"piko.sh/piko/internal/registry/registry_domain"
	"piko.sh/piko/internal/registry/registry_dto"
	"piko.sh/piko/internal/resolver/resolver_domain"
)

const (
	// defaultImageQuality is the default JPEG quality setting used when no quality value is
	// given.
	defaultImageQuality = 80

	// defaultStorageBackendID is the storage backend identifier for asset storage.
	defaultStorageBackendID = "local_disk_cache"

	// imageProfileNamePrefix is the prefix for generated image variant profile names.
	imageProfileNamePrefix = "image"

	// paramExpandedDensity records the density already applied to the transform key.
	paramExpandedDensity = "_density"

	// paramResponsive marks a responsive image before the annotator expands it. The key
	// matches the annotator's transformKeyResponsive.
	paramResponsive = "_responsive"

	// imageVariantTypeTag is the tag value that marks a profile as an image variant.
	imageVariantTypeTag = "image-variant"

	// imageCapabilityName is the name used for image transform profiles.
	imageCapabilityName = capabilities_dto.CapabilityImageTransform

	// assetDependencySource is the dependency key for the original source asset.
	assetDependencySource = "source"

	// defaultImagePriority is the priority level for image variant profiles.
	defaultImagePriority = registry_dto.PriorityWant

	// defaultImageFileExtension is the fallback file extension for image variants.
	defaultImageFileExtension = ".img"

	// fieldAssetPath is the logging field name for asset paths.
	fieldAssetPath = "asset_path"

	// fieldFormat is the parameter key for the image format setting.
	fieldFormat = "format"

	// fieldQuality is the parameter key for the image quality setting.
	fieldQuality = "quality"

	// imageFormatWebP is the WebP image format, the default output format for image
	// variants.
	imageFormatWebP = "webp"

	// percentMax is the value used for percentage calculations.
	percentMax = 100

	// paramPlaceholder is the parameter key that enables LQIP generation.
	paramPlaceholder = "placeholder"

	// paramPlaceholderWidth is the parameter key for the LQIP image width.
	paramPlaceholderWidth = "placeholder-width"

	// paramPlaceholderHeight is the parameter name for the LQIP image height.
	paramPlaceholderHeight = "placeholder-height"

	// paramPlaceholderQuality is the parameter name for LQIP image quality.
	paramPlaceholderQuality = "placeholder-quality"

	// paramPlaceholderBlur is the parameter name for LQIP image blur radius.
	paramPlaceholderBlur = "placeholder-blur"

	// videoProfileNamePrefix is the prefix used in video variant profile names.
	videoProfileNamePrefix = "hls"

	// videoVariantTypeTag is the tag value that marks video variant profiles.
	videoVariantTypeTag = "video-variant"

	// videoCapabilityName is the capability name for video transcoding.
	videoCapabilityName = capabilities_dto.CapabilityVideoTranscode

	// fallbackVideoSegmentDuration is the fallback HLS segment duration when not configured.
	fallbackVideoSegmentDuration = 10
)

var (
	// standardViewportWidths defines viewport widths used to resolve 'vw' units into
	// concrete pixel values.
	standardViewportWidths = []int{320, 640, 768, 1024, 1280, 1536, 1920}

	// defaultScreens defines standard responsive breakpoints for converting
	// viewport-relative sizes (like "sm:50vw") to concrete pixel widths. These match common
	// CSS framework conventions.
	defaultScreens = map[string]int{
		"sm":  640,
		"md":  768,
		"lg":  1024,
		"xl":  1280,
		"2xl": 1536,
	}

	_ = defaultScreens

	// fallbackVideoQualities defines the fallback quality levels when not configured.
	fallbackVideoQualities = []string{"1080p", "720p", "480p"}

	// videoQualityConfigs maps quality names to their encoding settings.
	videoQualityConfigs = map[string]videoQualityConfig{
		"1080p": {resolution: "1920x1080", bitrate: "5000k", bandwidth: 5000000},
		"720p":  {resolution: "1280x720", bitrate: "2500k", bandwidth: 2500000},
		"480p":  {resolution: "854x480", bitrate: "1000k", bandwidth: 1000000},
		"360p":  {resolution: "640x360", bitrate: "500k", bandwidth: 500000},
	}
)

// assetByteReader reads the bytes of an asset at an absolute path. The project FSReader
// satisfies it and confines external-module reads to the owning module's directory.
type assetByteReader interface {
	// ReadFile reads the bytes of the asset at the given absolute path.
	//
	// Takes path (string) which is the absolute path of the asset to read.
	//
	// Returns []byte which is the asset content.
	// Returns error when the asset cannot be read.
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

// AssetPipelineOrchestrator translates high-level asset requirements from a build
// manifest into detailed processing instructions for the registry. It implements
// AssetPipelinePort, acting as the bridge between the annotator's output and the
// orchestrator's input.
type AssetPipelineOrchestrator struct {
	// registryService stores and updates artefacts in the registry.
	registryService registry_domain.RegistryService

	// assetsConfig holds asset profiles and video defaults. Separate from ServerConfig
	// because assets are configured programmatically.
	assetsConfig *config.AssetsConfig

	// resolver maps a module-absolute asset path to its on-disk location. When nil, the
	// pipeline cannot identify or read external-module assets and skips byte seeding.
	resolver resolver_domain.ResolverPort

	// reader reads external-module asset bytes for seeding into the registry. When nil, byte
	// seeding is skipped.
	reader assetByteReader

	// variantsOnDemand leaves responsive image variants to be generated when first
	// requested, because the build has no image transformer; see WithImageVariantsOnDemand.
	variantsOnDemand bool
}

// NewAssetPipelineOrchestrator creates a new asset pipeline orchestrator.
//
// Takes registry (RegistryService) which provides access to registry services.
// Takes assetsConfig (*AssetsConfig) which holds asset profiles and video defaults; may
// be nil for default behaviour.
// Takes resolver (ResolverPort) which locates external-module assets; may be nil to skip
// external-asset byte seeding.
// Takes reader (assetByteReader) which reads external-module asset bytes; may be nil to
// skip external-asset byte seeding.
// Takes opts (...AssetPipelineOption) which adjust the pipeline.
//
// Returns *AssetPipelineOrchestrator which is ready for use.
func NewAssetPipelineOrchestrator(
	registry registry_domain.RegistryService,
	assetsConfig *config.AssetsConfig,
	resolver resolver_domain.ResolverPort,
	reader assetByteReader,
	opts ...AssetPipelineOption,
) *AssetPipelineOrchestrator {
	p := &AssetPipelineOrchestrator{
		registryService:  registry,
		assetsConfig:     assetsConfig,
		resolver:         resolver,
		reader:           reader,
		variantsOnDemand: false,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// AssetPipelineOption configures an AssetPipelineOrchestrator.
type AssetPipelineOption func(*AssetPipelineOrchestrator)

// ProcessBuildResult is the main entry point for asset processing. It iterates through
// the final asset manifest from a build, generates the necessary DesiredProfiles for each
// asset, and upserts them into the registry.
//
// Takes result (*annotator_dto.ProjectAnnotationResult) which contains the build output
// including the final asset manifest to process.
//
// Returns error which wraps ErrMissingSrcsetProfiles when a generated srcset references a
// variant no profile produces; individual asset failures are logged and do not halt the
// pipeline.
func (p *AssetPipelineOrchestrator) ProcessBuildResult(ctx context.Context, result *annotator_dto.ProjectAnnotationResult) error {
	ctx, span, l := log.Span(ctx, "AssetPipelineOrchestrator.ProcessBuildResult")
	defer span.End()

	if result == nil || len(result.FinalAssetManifest) == 0 {
		l.Trace("No asset manifest found in build result, nothing to process.")
		return nil
	}

	l.Trace("Processing build asset manifest to generate registry profiles...", logger_domain.Int("asset_count", len(result.FinalAssetManifest)))

	var referenced map[string][]string
	if !p.variantsOnDemand {
		referenced = srcsetVariantKeys(result.ComponentResults)
	}
	produced := make(map[string]map[string]struct{}, len(result.FinalAssetManifest))
	for _, asset := range result.FinalAssetManifest {
		names := produced[asset.SourcePath]
		if names == nil {
			names = make(map[string]struct{})
			produced[asset.SourcePath] = names
		}
		profiles := p.processManifestAsset(ctx, asset, referenced[asset.SourcePath])
		for i := range profiles {
			names[profiles[i].Name] = struct{}{}
		}
	}

	l.Trace("Finished processing asset manifest.")
	if p.variantsOnDemand {
		return nil
	}
	return verifySrcsetProfiles(result.ComponentResults, produced)
}

// processManifestAsset registers an asset and its profiles, logging failures without
// aborting the remaining assets.
//
// Takes asset (*annotator_dto.FinalAssetDependency) which is the manifest entry to
// process.
// Takes srcsetKeys ([]string) which names the variants generated srcsets reference for
// the asset, to build as well.
//
// Returns []registry_dto.NamedProfile which holds the profiles generated for the asset.
func (p *AssetPipelineOrchestrator) processManifestAsset(
	ctx context.Context,
	asset *annotator_dto.FinalAssetDependency,
	srcsetKeys []string,
) []registry_dto.NamedProfile {
	ctx, l := logger_domain.From(ctx, log)
	l.Trace("Processing asset", logger_domain.String(fieldAssetPath, asset.SourcePath), logger_domain.String("asset_type", asset.AssetType))

	var desiredProfiles []registry_dto.NamedProfile

	switch asset.AssetType {
	case "img":
		desiredProfiles = p.addSrcsetVariants(p.generateImageProfiles(asset), asset, srcsetKeys)
	case "video":
		desiredProfiles = p.generateVideoProfiles(asset)
	default:
		desiredProfiles = assetprofile_domain.GetProfilesForFile(asset.SourcePath, ResolverModuleName(p.resolver))
	}

	var sourceData io.Reader
	if p.isExternalSeedableAsset(asset) {
		if data, ok := p.readExternalAssetBytes(ctx, asset.SourcePath); ok {
			sourceData = bytes.NewReader(data)
		}
	}

	if len(desiredProfiles) == 0 && sourceData == nil {
		l.Trace("No desired profiles or source bytes for asset, skipping.", logger_domain.String(fieldAssetPath, asset.SourcePath))
		return nil
	}

	l.Trace("Upserting asset",
		logger_domain.Int("profile_count", len(desiredProfiles)),
		logger_domain.Bool("seeded_bytes", sourceData != nil),
		logger_domain.String(fieldAssetPath, asset.SourcePath),
	)

	if _, err := p.registryService.UpsertArtefact(
		ctx,
		asset.SourcePath,
		asset.SourcePath,
		sourceData,
		defaultStorageBackendID,
		desiredProfiles,
	); err != nil {
		l.Error("Failed to upsert asset with generated profiles", logger_domain.Error(err), logger_domain.String(fieldAssetPath, asset.SourcePath))
	}
	return desiredProfiles
}

// isExternalSeedableAsset reports whether an external-module asset needs its bytes
// seeded.
//
// This is true only for an asset owned by an external Go module that is served or inlined
// from the registry at runtime: raster images (served and transformed via the asset
// pipeline) and svg (loaded raw via render-time GetAssetRawSVG). Video is excluded (a
// separate transcoding pipeline), and local assets are excluded because the build's
// filesystem walk already seeds them.
//
// Takes asset (*annotator_dto.FinalAssetDependency) which is the manifest entry to
// classify.
//
// Returns bool which is true only for an external-module asset that needs seeding.
func (p *AssetPipelineOrchestrator) isExternalSeedableAsset(asset *annotator_dto.FinalAssetDependency) bool {
	switch asset.AssetType {
	case "img", "picture", "pml-img", "svg":
	default:
		return false
	}

	if p.resolver == nil || p.reader == nil {
		return false
	}

	moduleName := p.resolver.GetModuleName()
	return moduleName != "" && !strings.HasPrefix(asset.SourcePath, moduleName+"/")
}

// readExternalAssetBytes resolves a module-absolute asset path to disk and reads it.
// Failures are logged and reported as a miss rather than returned as errors: a missing or
// unreadable external asset degrades to the prior profile-only behaviour, not a build
// error.
//
// Takes sourcePath (string) which is the module-absolute asset path.
//
// Returns []byte which is the asset content, or nil when the read failed.
// Returns bool which is true when the read succeeded.
func (p *AssetPipelineOrchestrator) readExternalAssetBytes(ctx context.Context, sourcePath string) ([]byte, bool) {
	ctx, l := logger_domain.From(ctx, log)

	absolutePath, err := p.resolver.ResolveAssetPath(ctx, sourcePath, "")
	if err != nil {
		l.Warn("Could not resolve external asset path; skipping byte seed",
			logger_domain.String(fieldAssetPath, sourcePath), logger_domain.Error(err))
		return nil, false
	}

	data, err := p.reader.ReadFile(ctx, absolutePath)
	if err != nil {
		l.Warn("Could not read external asset bytes; skipping byte seed",
			logger_domain.String(fieldAssetPath, sourcePath), logger_domain.Error(err))
		return nil, false
	}

	return data, true
}

// imageProfileConfig holds parsed configuration for generating image profiles.
type imageProfileConfig struct {
	// standardParams holds standard transformation parameters such as fit and aspectratio.
	standardParams map[string]string

	// modifiers are provider-specific passthrough modifiers (greyscale, blur, sharpen,
	// etc.).
	modifiers map[string]string

	// requiredWidths is the list of pixel widths to generate.
	requiredWidths []int

	// formats lists the output image formats such as "webp", "avif", or "jpeg".
	formats []string

	// quality is the image compression level from 1 to 100.
	quality int
}

// generateImageProfiles handles piko:img assets by parsing rich transformation parameters
// (sizes, densities, formats) and generating NamedProfiles for every required image
// variant.
//
// Takes asset (*annotator_dto.FinalAssetDependency) which provides the asset metadata and
// transformation parameters to process.
//
// Returns []registry_dto.NamedProfile which contains all generated image variant
// profiles, including placeholder if configured.
func (p *AssetPipelineOrchestrator) generateImageProfiles(asset *annotator_dto.FinalAssetDependency) []registry_dto.NamedProfile {
	params := asset.TransformationParams
	imageConfig := p.parseImageConfig(params, asset.SourcePath)

	profiles := p.generateVariantProfiles(imageConfig)

	if p.shouldGeneratePlaceholder(params) {
		if profile := p.generatePlaceholderProfile(params, imageConfig.quality, imageConfig.standardParams, imageConfig.modifiers); profile != nil {
			profiles = append(profiles, *profile)
		}
	}

	return profiles
}

// parseImageConfig extracts all configuration needed for image profile generation.
//
// Takes params (map[string][]string) which contains the image parameters such as sizes,
// densities, quality, and format settings.
// Takes sourcePath (string) which is the path to the source image file.
//
// Returns imageProfileConfig which contains the parsed configuration including required
// widths, quality settings, formats, and modifiers.
func (p *AssetPipelineOrchestrator) parseImageConfig(params map[string][]string, sourcePath string) imageProfileConfig {
	return imageProfileConfig{
		requiredWidths: p.calculateRequiredWidths(params["sizes"], params["densities"]),
		quality:        p.parseQuality(params[fieldQuality]),
		formats:        p.parseFormats(params[fieldFormat], sourcePath),
		standardParams: p.extractStandardParams(params),
		modifiers:      p.getPassthroughModifiers(params),
	}
}

// generateVariantProfiles creates a NamedProfile for each width/format combination.
//
// Takes imageConfig (imageProfileConfig) which specifies the required widths and formats
// for variant generation.
//
// Returns []registry_dto.NamedProfile which contains the generated profiles for all
// width/format combinations.
func (*AssetPipelineOrchestrator) generateVariantProfiles(imageConfig imageProfileConfig) []registry_dto.NamedProfile {
	profiles := make([]registry_dto.NamedProfile, 0, len(imageConfig.formats)*len(imageConfig.requiredWidths))
	for _, width := range imageConfig.requiredWidths {
		for _, format := range imageConfig.formats {
			profiles = append(profiles, createVariantProfile(width, format, imageConfig))
		}
	}
	return profiles
}

// addSrcsetVariants adds the variants referenced by srcset, including their quality
// modifiers.
//
// Takes profiles ([]registry_dto.NamedProfile) which holds the asset's profiles so far.
// Takes asset (*annotator_dto.FinalAssetDependency) which supplies the image parameters.
// Takes keys ([]string) which names the referenced variants.
//
// Returns []registry_dto.NamedProfile which holds the profiles with the variants added.
func (p *AssetPipelineOrchestrator) addSrcsetVariants(
	profiles []registry_dto.NamedProfile,
	asset *annotator_dto.FinalAssetDependency,
	keys []string,
) []registry_dto.NamedProfile {
	if len(keys) == 0 {
		return profiles
	}
	imageConfig := p.parseImageConfig(asset.TransformationParams, asset.SourcePath)
	for _, key := range keys {
		width, format, ok := parseVariantKey(key)
		if !ok || slices.ContainsFunc(profiles, func(profile registry_dto.NamedProfile) bool { return profile.Name == key }) {
			continue
		}
		profiles = append(profiles, createVariantProfile(width, format, imageConfig))
	}
	return profiles
}

// shouldGeneratePlaceholder reports whether LQIP generation is enabled in the params.
//
// Takes params (map[string][]string) which contains the request parameters.
//
// Returns bool which is true when LQIP generation is explicitly enabled via values like
// "true", "yes", "1", or "enabled".
func (*AssetPipelineOrchestrator) shouldGeneratePlaceholder(params map[string][]string) bool {
	if placeholderValues, ok := params[paramPlaceholder]; ok && len(placeholderValues) > 0 {
		value := strings.ToLower(placeholderValues[0])
		return value == "true" || value == "yes" || value == "1" || value == "enabled"
	}
	return false
}

// generatePlaceholderProfile creates a profile for generating a low-quality image preview
// variant.
//
// Takes params (map[string][]string) which provides the query parameters that drive
// variant sizing, quality, and blur radius.
// Takes standardParams (map[string]string) which provides standard rendering parameters
// to include in the profile.
//
// Returns *registry_dto.NamedProfile which is the configured low-quality preview profile
// ready for image processing.
func (*AssetPipelineOrchestrator) generatePlaceholderProfile(
	params map[string][]string,
	_ int,
	standardParams map[string]string,
	_ map[string]string,
) *registry_dto.NamedProfile {
	var capabilityParams registry_dto.ProfileParams
	capabilityParams.SetByName(paramPlaceholder, "true")

	if widthValues, ok := params[paramPlaceholderWidth]; ok && len(widthValues) > 0 {
		capabilityParams.SetByName(paramPlaceholderWidth, widthValues[0])
	} else {
		capabilityParams.SetByName(paramPlaceholderWidth, "20")
	}

	if heightValues, ok := params[paramPlaceholderHeight]; ok && len(heightValues) > 0 {
		capabilityParams.SetByName(paramPlaceholderHeight, heightValues[0])
	}

	if qualityValues, ok := params[paramPlaceholderQuality]; ok && len(qualityValues) > 0 {
		capabilityParams.SetByName(paramPlaceholderQuality, qualityValues[0])
	} else {
		capabilityParams.SetByName(paramPlaceholderQuality, "10")
	}

	if blurValues, ok := params[paramPlaceholderBlur]; ok && len(blurValues) > 0 {
		capabilityParams.SetByName(paramPlaceholderBlur, blurValues[0])
	} else {
		capabilityParams.SetByName(paramPlaceholderBlur, "5.0")
	}

	for k, v := range standardParams {
		capabilityParams.SetByName(k, v)
	}

	if formatValues, ok := params[fieldFormat]; ok && len(formatValues) > 0 {
		formats := strings.Split(formatValues[0], ",")
		if len(formats) > 0 {
			capabilityParams.SetByName(fieldFormat, strings.TrimSpace(formats[0]))
		}
	} else {
		capabilityParams.SetByName(fieldFormat, imageFormatWebP)
	}

	placeholderFormat, _ := capabilityParams.GetByName(fieldFormat)
	var resultingTags registry_dto.Tags
	resultingTags.SetByName("type", "image-placeholder")
	resultingTags.SetByName("storageBackendId", defaultStorageBackendID)
	resultingTags.SetByName("fileExtension", ".placeholder"+imageFileExtension(placeholderFormat))
	resultingTags.SetByName("mimeType", imageMimeType(placeholderFormat))

	var dependencies registry_dto.Dependencies
	dependencies.Add(assetDependencySource)

	return &registry_dto.NamedProfile{
		Name: "placeholder",
		Profile: registry_dto.DesiredProfile{
			CapabilityName: string(imageCapabilityName),
			Params:         capabilityParams,
			DependsOn:      dependencies,
			Priority:       registry_dto.PriorityNeed,
			ResultingTags:  resultingTags,
		},
	}
}

// extractStandardParams extracts known standard transformation parameters that should be
// passed to every variant, such as fit mode and aspect ratio.
//
// Takes params (map[string][]string) which contains the raw query parameters.
//
// Returns map[string]string which contains the first value for each known standard
// parameter key.
func (*AssetPipelineOrchestrator) extractStandardParams(params map[string][]string) map[string]string {
	standard := make(map[string]string)

	standardKeys := []string{
		"fit", "crop", "aspectratio", "withoutenlargement",
		"background", "provider", "height",
	}

	for _, key := range standardKeys {
		if values, ok := params[key]; ok && len(values) > 0 {
			standard[key] = values[0]
		}
	}

	return standard
}

// calculateRequiredWidths parses size and density values to produce a sorted list of
// unique pixel widths that need to be generated.
//
// Takes sizes ([]string) which contains the size values to parse.
// Takes densities ([]string) which contains the density multipliers to apply.
//
// Returns []int which contains the sorted, unique pixel widths to generate.
func (*AssetPipelineOrchestrator) calculateRequiredWidths(sizes, densities []string) []int {
	baseWidths := parseSizesToWidths(sizes)
	if len(baseWidths) == 0 {
		return nil
	}

	finalWidths := applyDensitiesToWidths(baseWidths, densities)
	return widthSetToSortedSlice(finalWidths)
}

// parseQuality extracts a quality value from the given slice of strings.
//
// Takes qualityValues ([]string) which contains quality settings to parse.
//
// Returns int which is the parsed quality value, or a default if parsing fails or the
// value is outside the valid range.
func (*AssetPipelineOrchestrator) parseQuality(qualityValues []string) int {
	if len(qualityValues) > 0 {
		q, err := strconv.Atoi(qualityValues[0])
		if err == nil && q >= 1 && q <= percentMax {
			return q
		}
	}
	return defaultImageQuality
}

// parseFormats determines which output formats to use.
//
// Takes formatValues ([]string) which specifies the desired output formats.
// Takes sourcePath (string) which provides the original file path for its extension.
//
// Returns []string which contains the output formats. When formatValues is empty, returns
// webp, avif, and the original file format.
func (*AssetPipelineOrchestrator) parseFormats(formatValues []string, sourcePath string) []string {
	if len(formatValues) > 0 {
		return formatValues
	}
	originalExt := strings.TrimPrefix(filepath.Ext(sourcePath), ".")
	return []string{imageFormatWebP, "avif", originalExt}
}

// getPassthroughModifiers collects extra image parameters that are not part of the
// standard sizing or format settings, so they can be passed directly to the image
// transformer.
//
// This excludes all standard parameters and placeholder parameters, leaving only
// provider-specific image modifiers such as greyscale, blur, or sharpen.
//
// Takes params (map[string][]string) which contains all query parameters from the
// request.
//
// Returns map[string]string which contains only the provider-specific modifiers, with
// each key mapped to its first value.
func (*AssetPipelineOrchestrator) getPassthroughModifiers(params map[string][]string) map[string]string {
	modifiers := make(map[string]string)

	reservedKeys := map[string]struct{}{
		"src":        {},
		"sizes":      {},
		"densities":  {},
		fieldFormat:  {},
		fieldQuality: {},

		"width":              {},
		"height":             {},
		"fit":                {},
		"crop":               {},
		"aspectratio":        {},
		"withoutenlargement": {},
		"background":         {},
		"provider":           {},

		paramExpandedDensity: {},
		paramResponsive:      {},

		paramPlaceholder:        {},
		paramPlaceholderWidth:   {},
		paramPlaceholderHeight:  {},
		paramPlaceholderQuality: {},
		paramPlaceholderBlur:    {},
	}

	for key, values := range params {
		if _, isReserved := reservedKeys[key]; !isReserved && len(values) > 0 {
			modifiers[key] = values[0]
		}
	}

	return modifiers
}

// videoQualityConfig holds the encoding settings for a video quality level.
type videoQualityConfig struct {
	// resolution specifies the video dimensions in "WIDTHxHEIGHT" format, for example
	// "1920x1080".
	resolution string

	// bitrate specifies the video encoding bit rate, for example "5000k".
	bitrate string

	// bandwidth is the target bitrate in bits per second, for example 5000000.
	bandwidth int
}

// generateVideoProfiles handles piko:video assets by parsing quality parameters and
// generating NamedProfiles for every required HLS variant.
//
// Takes asset (*annotator_dto.FinalAssetDependency) which provides the asset metadata and
// transformation parameters to process.
//
// Returns []registry_dto.NamedProfile which contains all generated video variant
// profiles.
func (p *AssetPipelineOrchestrator) generateVideoProfiles(
	asset *annotator_dto.FinalAssetDependency,
) []registry_dto.NamedProfile {
	params := asset.TransformationParams

	qualities := p.parseVideoQualities(params)
	segmentDuration := p.parseSegmentDuration(params)

	return p.buildVideoProfiles(qualities, segmentDuration)
}

// parseVideoQualities returns the distinct valid video qualities referenced by the
// manifest.
//
// Takes params (map[string][]string) which contains the video parameters; an entry may
// hold several comma-separated levels.
//
// Returns []string which contains the quality levels to generate, or the configured
// defaults when none is named.
func (p *AssetPipelineOrchestrator) parseVideoQualities(
	params map[string][]string,
) []string {
	var result []string
	for _, entry := range params["qualities"] {
		for q := range strings.SplitSeq(entry, ",") {
			q = strings.TrimSpace(q)
			if _, ok := videoQualityConfigs[q]; ok && !slices.Contains(result, q) {
				result = append(result, q)
			}
		}
	}
	if len(result) > 0 {
		return result
	}

	if p.assetsConfig != nil && len(p.assetsConfig.Video.DefaultQualities) > 0 {
		return p.assetsConfig.Video.DefaultQualities
	}
	return fallbackVideoQualities
}

// parseSegmentDuration gets the HLS segment duration from video parameters.
//
// Takes params (map[string][]string) which holds the video parameters.
//
// Returns int which is the segment duration in seconds, using the config default or a
// fallback value if not specified.
func (p *AssetPipelineOrchestrator) parseSegmentDuration(
	params map[string][]string,
) int {
	if durationParams, ok := params["segment-duration"]; ok && len(durationParams) > 0 {
		if duration, err := strconv.Atoi(durationParams[0]); err == nil && duration > 0 {
			return duration
		}
	}

	if p.assetsConfig != nil && p.assetsConfig.Video.DefaultSegmentDuration > 0 {
		return p.assetsConfig.Video.DefaultSegmentDuration
	}
	return fallbackVideoSegmentDuration
}

// buildVideoProfiles creates named profiles for each video quality level.
//
// Takes qualities ([]string) which contains the quality levels to create.
// Takes segmentDuration (int) which sets the HLS segment length in seconds.
//
// Returns []registry_dto.NamedProfile which holds the HLS encoding profiles.
func (*AssetPipelineOrchestrator) buildVideoProfiles(
	qualities []string,
	segmentDuration int,
) []registry_dto.NamedProfile {
	profiles := make([]registry_dto.NamedProfile, 0, len(qualities))

	for _, quality := range qualities {
		qualityConfig, ok := videoQualityConfigs[quality]
		if !ok {
			continue
		}

		profileName := videoProfileNamePrefix + "_" + quality

		profiles = append(profiles, assetprofile_domain.MakeProfile(
			profileName,
			registry_dto.PriorityNeed,
			videoCapabilityName.String(),
			assetDependencySource,
			map[string]string{
				"Type":       videoVariantTypeTag,
				fieldQuality: quality,
				"mimeType":   "application/x-mpegURL",
			},
			map[string]string{
				"resolution":       qualityConfig.resolution,
				"bitrate":          qualityConfig.bitrate,
				"segment_duration": strconv.Itoa(segmentDuration),
			},
		))
	}

	return profiles
}

// WithImageVariantsOnDemand leaves the width variants a responsive image's srcset names
// to be generated when they are first requested, rather than building them. A build
// process with no image transformer cannot build them, while the server it builds for
// can.
//
// Returns AssetPipelineOption which applies the setting.
func WithImageVariantsOnDemand() AssetPipelineOption {
	return func(p *AssetPipelineOrchestrator) {
		p.variantsOnDemand = true
	}
}

// srcsetVariantKeys collects the image variants the generated templates' srcsets
// reference, by the image's source path.
//
// Takes components (map[string]*annotator_dto.AnnotationResult) which holds the annotated
// templates.
//
// Returns map[string][]string which maps each image's source path to its referenced
// variant keys, each once.
func srcsetVariantKeys(components map[string]*annotator_dto.AnnotationResult) map[string][]string {
	keys := make(map[string][]string)
	for _, component := range components {
		if component == nil || component.AnnotatedAST == nil {
			continue
		}
		component.AnnotatedAST.Walk(func(node *ast_domain.TemplateNode) bool {
			addSrcsetVariantKeys(keys, node)
			return true
		})
	}
	return keys
}

// addSrcsetVariantKeys records the image variants one template node's srcset references
// under the node's src attribute, skipping variants already recorded.
//
// Takes keys (map[string][]string) which maps each image's source path to its referenced
// variant keys, and is updated in place.
// Takes node (*ast_domain.TemplateNode) which is the template node to inspect.
func addSrcsetVariantKeys(keys map[string][]string, node *ast_domain.TemplateNode) {
	if node.GoAnnotations == nil || len(node.GoAnnotations.Srcset) == 0 {
		return
	}
	src, _ := node.GetAttribute("src")
	for _, variant := range node.GoAnnotations.Srcset {
		if !slices.Contains(keys[src], variant.VariantKey) {
			keys[src] = append(keys[src], variant.VariantKey)
		}
	}
}

// verifySrcsetProfiles checks that every image variant a generated srcset references is a
// profile the build registers for that image, so no srcset URL serves nothing.
//
// Takes components (map[string]*annotator_dto.AnnotationResult) which holds the annotated
// templates whose srcset entries are checked.
// Takes produced (map[string]map[string]struct{}) which maps each image's source path to
// the profile names registered for it.
//
// Returns error which wraps ErrMissingSrcsetProfiles and names the missing variants, or
// nil when every referenced variant is produced.
func verifySrcsetProfiles(
	components map[string]*annotator_dto.AnnotationResult,
	produced map[string]map[string]struct{},
) error {
	var missing []string
	for src, keys := range srcsetVariantKeys(components) {
		for _, key := range keys {
			if _, ok := produced[src][key]; !ok {
				missing = append(missing, src+"?v="+key)
			}
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	total := len(missing)
	const listed = 10
	if total > listed {
		missing = append(missing[:listed], fmt.Sprintf("and %d more", total-listed))
	}
	return fmt.Errorf("%w: %s", ErrMissingSrcsetProfiles, strings.Join(missing, ", "))
}

// parseVariantKey reads the width and format from an image variant key such as
// image_w600_webp.
//
// Takes key (string) which is the variant key.
//
// Returns int which is the width in pixels.
// Returns string which is the format.
// Returns bool which is false when key is not an image variant key.
func parseVariantKey(key string) (int, string, bool) {
	rest, found := strings.CutPrefix(key, imageProfileNamePrefix+"_w")
	if !found {
		return 0, "", false
	}
	widthText, format, found := strings.Cut(rest, "_")
	if !found || format == "" {
		return 0, "", false
	}
	width, err := strconv.Atoi(widthText)
	if err != nil || width <= 0 {
		return 0, "", false
	}
	return width, format, true
}

// createVariantProfile builds a single image variant profile for the given width and
// format.
//
// Takes width (int) which sets the target image width in pixels.
// Takes format (string) which sets the output image format.
// Takes imageConfig (imageProfileConfig) which provides the profile settings.
//
// Returns registry_dto.NamedProfile which contains the configured variant profile ready
// for registration.
func createVariantProfile(width int, format string, imageConfig imageProfileConfig) registry_dto.NamedProfile {
	profileName := fmt.Sprintf("%s_w%d_%s", imageProfileNamePrefix, width, format)

	capabilityParams := buildVariantParams(width, format, imageConfig)

	var resultingTags registry_dto.Tags
	resultingTags.SetByName("type", imageVariantTypeTag)
	resultingTags.SetByName("storageBackendId", defaultStorageBackendID)
	resultingTags.SetByName("fileExtension", imageFileExtension(format))
	resultingTags.SetByName("mimeType", imageMimeType(format))

	var dependencies registry_dto.Dependencies
	dependencies.Add(assetDependencySource)

	return registry_dto.NamedProfile{
		Name: profileName,
		Profile: registry_dto.DesiredProfile{
			CapabilityName: string(imageCapabilityName),
			Params:         capabilityParams,
			DependsOn:      dependencies,
			Priority:       defaultImagePriority,
			ResultingTags:  resultingTags,
		},
	}
}

// imageMimeType returns the MIME type of an image format, which every stored variant
// records.
//
// Takes format (string) which is the image format, such as "webp".
//
// Returns string which is the MIME type, or application/octet-stream for an unknown
// format.
func imageMimeType(format string) string {
	switch strings.ToLower(format) {
	case imageFormatWebP:
		return "image/webp"
	case "jpeg", "jpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "avif":
		return "image/avif"
	case "gif":
		return "image/gif"
	default:
		return "application/octet-stream"
	}
}

// imageFileExtension returns the file extension a variant in an image format is stored
// with.
//
// Takes format (string) which is the image format.
//
// Returns string which is the extension with its dot, or .img for an unknown format.
func imageFileExtension(format string) string {
	switch format := strings.ToLower(format); format {
	case "jpeg", "jpg":
		return ".jpg"
	case imageFormatWebP, "png", "avif", "gif":
		return "." + format
	default:
		return defaultImageFileExtension
	}
}

// buildVariantParams builds the parameters for an image variant.
//
// Takes width (int) which sets the target width in pixels.
// Takes format (string) which sets the output image format.
// Takes imageConfig (imageProfileConfig) which provides quality and extra settings.
//
// Returns registry_dto.ProfileParams which holds the assembled parameters.
func buildVariantParams(width int, format string, imageConfig imageProfileConfig) registry_dto.ProfileParams {
	var params registry_dto.ProfileParams
	params.SetByName("width", strconv.Itoa(width))
	params.SetByName(fieldFormat, format)
	params.SetByName(fieldQuality, strconv.Itoa(imageConfig.quality))

	for k, v := range imageConfig.standardParams {
		params.SetByName(k, v)
	}
	for k, v := range imageConfig.modifiers {
		params.SetByName(k, v)
	}
	return params
}

// parseSizesToWidths converts size specifications to a set of pixel widths.
//
// Takes sizes ([]string) which contains the size specifications to parse.
//
// Returns map[int]struct{} which contains the unique pixel widths from the size
// specifications.
func parseSizesToWidths(sizes []string) map[int]struct{} {
	widthSet := make(map[int]struct{})
	for _, size := range sizes {
		sizeValue := extractSizeValue(size)
		addWidthsForSizeValue(sizeValue, widthSet)
	}
	return widthSet
}

// extractSizeValue gets the size value from a string that may have a prefix. For example,
// "sm:50vw" returns "50vw", and "400px" returns "400px".
//
// Takes size (string) which is the size string, possibly with a breakpoint prefix
// separated by a colon.
//
// Returns string which is the size value with any whitespace removed.
func extractSizeValue(size string) string {
	parts := strings.Split(size, ":")
	if len(parts) > 1 {
		return strings.TrimSpace(parts[1])
	}
	return strings.TrimSpace(parts[0])
}

// addWidthsForSizeValue parses a size value and adds the resulting widths to the set.
//
// Takes sizeValue (string) which is a size ending in "px" or "vw".
// Takes widthSet (map[int]struct{}) which collects the resulting widths.
func addWidthsForSizeValue(sizeValue string, widthSet map[int]struct{}) {
	if pxValue, found := strings.CutSuffix(sizeValue, "px"); found {
		addPixelWidth(pxValue, widthSet)
		return
	}
	if vwValue, found := strings.CutSuffix(sizeValue, "vw"); found {
		addViewportWidths(vwValue, widthSet)
	}
}

// addPixelWidth parses a pixel width value and adds it to the width set.
//
// Takes pxValue (string) which is the pixel width to parse.
// Takes widthSet (map[int]struct{}) which collects valid pixel widths.
func addPixelWidth(pxValue string, widthSet map[int]struct{}) {
	width, err := strconv.Atoi(pxValue)
	if err == nil && width > 0 {
		widthSet[width] = struct{}{}
	}
}

// addViewportWidths calculates pixel widths from a viewport width percentage across
// standard screen widths.
//
// Takes vwValue (string) which is the viewport width as a percentage.
// Takes widthSet (map[int]struct{}) which collects the calculated widths.
func addViewportWidths(vwValue string, widthSet map[int]struct{}) {
	vw, err := strconv.Atoi(vwValue)
	if err != nil || vw <= 0 {
		return
	}
	for _, screenWidth := range standardViewportWidths {
		calculatedWidth := (screenWidth * vw) / percentMax
		if calculatedWidth > 0 {
			widthSet[calculatedWidth] = struct{}{}
		}
	}
}

// applyDensitiesToWidths creates width values scaled by density factors.
//
// Takes baseWidths (map[int]struct{}) which holds the starting width values.
// Takes densities ([]string) which lists density factors such as "2x" or "3x"; an entry
// may hold several, separated by commas or spaces.
//
// Returns map[int]struct{} which holds all widths, including the original values and any
// new widths created by applying the density factors.
func applyDensitiesToWidths(baseWidths map[int]struct{}, densities []string) map[int]struct{} {
	finalWidthSet := make(map[int]struct{}, len(baseWidths))
	for w := range baseWidths {
		finalWidthSet[w] = struct{}{}
	}

	for _, entry := range densities {
		for _, densityString := range strings.FieldsFunc(entry, isDensitySeparator) {
			multiplier, err := parseDensity(densityString)
			if err != nil || multiplier <= 1.0 {
				continue
			}
			applyDensityMultiplier(baseWidths, finalWidthSet, multiplier)
		}
	}
	return finalWidthSet
}

// isDensitySeparator reports whether r separates densities, which may be written with
// commas, spaces or both ("x1 x2", "1x, 2x").
//
// Takes r (rune) which is the character to test.
//
// Returns bool which is true for a comma or white space.
func isDensitySeparator(r rune) bool {
	return r == ',' || unicode.IsSpace(r)
}

// applyDensityMultiplier scales each base width by the given multiplier and adds the
// result to the final width set.
//
// Takes baseWidths (map[int]struct{}) which contains the original widths.
// Takes finalWidthSet (map[int]struct{}) which stores the scaled widths.
// Takes multiplier (float64) which is the density scale factor.
func applyDensityMultiplier(baseWidths, finalWidthSet map[int]struct{}, multiplier float64) {
	for w := range baseWidths {
		denseWidth := int(float64(w) * multiplier)
		if denseWidth > 0 {
			finalWidthSet[denseWidth] = struct{}{}
		}
	}
}

// widthSetToSortedSlice converts a width set to a sorted slice for consistent output.
//
// Takes widthSet (map[int]struct{}) which contains the widths to convert.
//
// Returns []int which contains the widths in ascending order, or nil if empty.
func widthSetToSortedSlice(widthSet map[int]struct{}) []int {
	if len(widthSet) == 0 {
		return nil
	}
	sortedWidths := make([]int, 0, len(widthSet))
	for w := range widthSet {
		sortedWidths = append(sortedWidths, w)
	}
	slices.Sort(sortedWidths)
	return sortedWidths
}

// parseDensity converts a density string (e.g. "x1", "2x", "3") into a float multiplier.
//
// Takes density (string) which is the density value to parse.
//
// Returns float64 which is the parsed density multiplier.
// Returns error when the density string cannot be parsed as a number.
func parseDensity(density string) (float64, error) {
	d := strings.ToLower(strings.TrimSpace(density))
	d = strings.TrimPrefix(d, "x")
	d = strings.TrimSuffix(d, "x")
	return strconv.ParseFloat(d, 64)
}
