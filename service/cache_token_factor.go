package service

import (
	"fmt"
	"math"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/shopspring/decimal"
)

const (
	cacheTokenFactorSourceDefault = "default"
	cacheTokenFactorSourceGroup   = "group"
	cacheTokenFactorSourceChannel = "channel"
)

type cacheTokenPolicy struct {
	factor        decimal.Decimal
	source        string
	groupFactor   *float64
	channelFactor *float64
}

type cacheTokenAdjustment struct {
	ReportedTokens  int
	BilledTokens    int
	Source          string
	GroupFactor     *float64
	ChannelFactor   *float64
	EffectiveFactor float64
}

func resolveCacheTokenPolicy(relayInfo *relaycommon.RelayInfo) cacheTokenPolicy {
	policy := cacheTokenPolicy{
		factor: decimal.NewFromInt(1),
		source: cacheTokenFactorSourceDefault,
	}
	if relayInfo == nil {
		return policy
	}
	if relayInfo.ChannelMeta != nil && relayInfo.CacheTokenPolicy != nil {
		snapshot := relayInfo.CacheTokenPolicy
		return cacheTokenPolicy{
			factor:        decimal.NewFromFloat(snapshot.EffectiveFactor),
			source:        snapshot.Source,
			groupFactor:   snapshot.GroupFactor,
			channelFactor: snapshot.ChannelFactor,
		}
	}

	if factor, ok := ratio_setting.LookupGroupCacheTokenFactor(relayInfo.UsingGroup); ok {
		groupFactor := factor
		policy.groupFactor = &groupFactor
		policy.factor = decimal.NewFromFloat(factor)
		policy.source = cacheTokenFactorSourceGroup
	}
	if relayInfo.ChannelMeta != nil && relayInfo.ChannelSetting.CacheTokenFactor != nil {
		channelFactor := relayInfo.ChannelSetting.EffectiveCacheTokenFactor()
		policy.channelFactor = &channelFactor
		policy.factor = decimal.NewFromFloat(channelFactor)
		policy.source = cacheTokenFactorSourceChannel
	}
	if relayInfo.ChannelMeta != nil {
		relayInfo.CacheTokenPolicy = &relaycommon.CacheTokenFactorPolicySnapshot{
			EffectiveFactor: policy.factor.InexactFloat64(),
			Source:          policy.source,
			GroupFactor:     policy.groupFactor,
			ChannelFactor:   policy.channelFactor,
		}
	}
	return policy
}

func (policy cacheTokenPolicy) isIdentity() bool {
	return policy.factor.Equal(decimal.NewFromInt(1))
}

func CacheTokenAdjustmentEnabled(relayInfo *relaycommon.RelayInfo) bool {
	return !resolveCacheTokenPolicy(relayInfo).isIdentity()
}

func AdjustCacheTokensForOpenAIClient(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) (*dto.Usage, bool) {
	if openAIUsageUsesUnadjustedAudioAccounting(relayInfo, usage) {
		return usage, false
	}
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	outerHasCache := hasOpenAICacheRead(usage)
	adjustedBillingUsage, billingChanged := adjustBillingUsage(policy, usage.BillingUsage)
	if !outerHasCache && !billingChanged {
		return usage, false
	}

	adjusted := cloneUsage(usage)
	if outerHasCache {
		scaleOpenAICacheRead(adjusted, policy.factor)
	}
	adjusted.BillingUsage = adjustedBillingUsage
	adjusted.CacheTokenFactorApplied = true
	return adjusted, true
}

func AdjustCacheTokensForClaudeClient(relayInfo *relaycommon.RelayInfo, usage *dto.ClaudeUsage) (*dto.ClaudeUsage, bool) {
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	outerHasCache := usage.CacheReadInputTokens > 0
	adjustedBillingUsage, billingChanged := adjustBillingUsage(policy, usage.BillingUsage)
	if !outerHasCache && !billingChanged {
		return usage, false
	}

	adjusted := cloneClaudeUsage(usage)
	if outerHasCache {
		reportedTokens := adjusted.CacheReadInputTokens
		adjusted.CacheReadInputTokens = scaleCacheTokenCount(reportedTokens, policy.factor)
		adjusted.InputTokens += reportedTokens - adjusted.CacheReadInputTokens
	}
	adjusted.BillingUsage = adjustedBillingUsage
	adjusted.CacheTokenFactorApplied = true
	return adjusted, true
}

func AdjustCacheTokensForGeminiClient(relayInfo *relaycommon.RelayInfo, usage *dto.GeminiUsageMetadata) (*dto.GeminiUsageMetadata, bool) {
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	outerHasCache := usage.CachedContentTokenCount > 0
	adjustedBillingUsage, billingChanged := adjustBillingUsage(policy, usage.BillingUsage)
	if !outerHasCache && !billingChanged {
		return usage, false
	}

	adjusted := cloneGeminiUsageMetadata(usage)
	if outerHasCache {
		adjusted.CachedContentTokenCount = scaleCacheTokenCount(adjusted.CachedContentTokenCount, policy.factor)
	}
	adjusted.BillingUsage = adjustedBillingUsage
	adjusted.CacheTokenFactorApplied = true
	return adjusted, true
}

func AdjustOpenAIUsageDataForClient(relayInfo *relaycommon.RelayInfo, data []byte, usagePath string, usage *dto.Usage) ([]byte, error) {
	adjusted, changed := AdjustCacheTokensForOpenAIClient(relayInfo, usage)
	if !changed {
		return data, nil
	}

	patches := []jsonIntPatch{
		{path: usageJSONPath(usagePath, "prompt_tokens_details.cached_tokens"), value: adjusted.PromptTokensDetails.CachedTokens},
		{path: usageJSONPath(usagePath, "input_tokens_details.cached_tokens"), value: inputCachedTokens(adjusted.InputTokensDetails)},
		{path: usageJSONPath(usagePath, "prompt_cache_hit_tokens"), value: adjusted.PromptCacheHitTokens},
	}
	adjustedCacheTokens := primaryOpenAICacheRead(adjusted)
	patches = append(patches,
		jsonIntPatch{path: usageJSONPath(usagePath, "cached_tokens"), value: adjustedCacheTokens},
		jsonIntPatch{path: "timings.cache_n", value: adjustedCacheTokens},
	)
	for index := range ojson.GetBytes(data, "choices").Array() {
		patches = append(patches, jsonIntPatch{
			path:  fmt.Sprintf("choices.%d.usage.cached_tokens", index),
			value: adjustedCacheTokens,
		})
	}
	cacheMissPath := usageJSONPath(usagePath, "prompt_cache_miss_tokens")
	cacheMiss := ojson.GetBytes(data, cacheMissPath)
	cacheReadReduction := primaryOpenAICacheRead(usage) - adjustedCacheTokens
	if usage.PromptCacheHitTokens > 0 {
		cacheReadReduction = usage.PromptCacheHitTokens - adjusted.PromptCacheHitTokens
	}
	cacheMissTokens := cacheMiss.Int()
	if cacheMiss.Type == ojson.Number && cacheReadReduction > 0 && cacheMissTokens >= 0 && cacheMissTokens <= math.MaxInt64-int64(cacheReadReduction) {
		var err error
		data, err = ojson.SetBytes(data, cacheMissPath, cacheMissTokens+int64(cacheReadReduction))
		if err != nil {
			return nil, err
		}
	}
	patches = append(patches, cachedTokenDetailPatches(usageJSONPath(usagePath, "prompt_tokens_details.cached_tokens_details"), adjusted.PromptTokensDetails.CachedTokensDetails)...)
	if adjusted.InputTokensDetails != nil {
		patches = append(patches, cachedTokenDetailPatches(usageJSONPath(usagePath, "input_tokens_details.cached_tokens_details"), adjusted.InputTokensDetails.CachedTokensDetails)...)
	}
	return applyExistingJSONIntPatches(data, patches)
}

func AdjustClaudeUsageDataForClient(relayInfo *relaycommon.RelayInfo, data []byte, usagePath string, usage *dto.ClaudeUsage) ([]byte, error) {
	adjusted, changed := AdjustCacheTokensForClaudeClient(relayInfo, usage)
	if !changed {
		return data, nil
	}

	cacheReadPath := usageJSONPath(usagePath, "cache_read_input_tokens")
	if !ojson.GetBytes(data, cacheReadPath).Exists() {
		return data, nil
	}
	patched, err := ojson.SetBytes(data, cacheReadPath, adjusted.CacheReadInputTokens)
	if err != nil {
		return nil, err
	}
	return ojson.SetBytes(patched, usageJSONPath(usagePath, "input_tokens"), adjusted.InputTokens)
}

func AdjustGeminiUsageDataForClient(relayInfo *relaycommon.RelayInfo, data []byte, usagePath string, usage *dto.GeminiUsageMetadata) ([]byte, error) {
	adjusted, changed := AdjustCacheTokensForGeminiClient(relayInfo, usage)
	if !changed {
		return data, nil
	}

	path := usageJSONPath(usagePath, "cachedContentTokenCount")
	if !ojson.GetBytes(data, path).Exists() {
		return data, nil
	}
	return ojson.SetBytes(data, path, adjusted.CachedContentTokenCount)
}

func AdjustCacheTokensForClientResponse(relayInfo *relaycommon.RelayInfo, value any) any {
	switch response := value.(type) {
	case *dto.OpenAITextResponse:
		if response == nil {
			return value
		}
		usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, &response.Usage)
		if !changed {
			return value
		}
		clone := *response
		clone.Usage = *usage
		return &clone
	case dto.OpenAITextResponse:
		usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, &response.Usage)
		if changed {
			response.Usage = *usage
		}
		return response
	case *dto.ChatCompletionsStreamResponse:
		if response == nil || response.Usage == nil {
			return value
		}
		usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, response.Usage)
		if !changed {
			return value
		}
		clone := *response
		clone.Usage = usage
		return &clone
	case dto.ChatCompletionsStreamResponse:
		if response.Usage != nil {
			usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, response.Usage)
			if changed {
				response.Usage = usage
			}
		}
		return response
	case *dto.OpenAIResponsesResponse:
		if response == nil || response.Usage == nil {
			return value
		}
		usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, response.Usage)
		if !changed {
			return value
		}
		clone := *response
		clone.Usage = usage
		return &clone
	case dto.OpenAIResponsesResponse:
		if response.Usage != nil {
			usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, response.Usage)
			if changed {
				response.Usage = usage
			}
		}
		return response
	case *dto.ClaudeResponse:
		adjusted, changed := adjustClaudeResponse(relayInfo, response)
		if changed {
			return adjusted
		}
		return value
	case dto.ClaudeResponse:
		adjusted, changed := adjustClaudeResponse(relayInfo, &response)
		if changed {
			return *adjusted
		}
		return response
	case []*dto.ClaudeResponse:
		var adjustedResponses []*dto.ClaudeResponse
		for index, item := range response {
			adjusted, changed := adjustClaudeResponse(relayInfo, item)
			if !changed {
				continue
			}
			if adjustedResponses == nil {
				adjustedResponses = append([]*dto.ClaudeResponse(nil), response...)
			}
			adjustedResponses[index] = adjusted
		}
		if adjustedResponses != nil {
			return adjustedResponses
		}
		return value
	case *dto.GeminiChatResponse:
		if response == nil {
			return value
		}
		usage, changed := AdjustCacheTokensForGeminiClient(relayInfo, &response.UsageMetadata)
		if !changed {
			return value
		}
		clone := *response
		clone.UsageMetadata = *usage
		return &clone
	case dto.GeminiChatResponse:
		usage, changed := AdjustCacheTokensForGeminiClient(relayInfo, &response.UsageMetadata)
		if changed {
			response.UsageMetadata = *usage
		}
		return response
	case relayconvert.ChatToResponsesStreamEvent:
		response.Payload = adjustResponsesStreamResponseForClient(relayInfo, response.Payload)
		return response
	case *relayconvert.ChatToResponsesStreamEvent:
		if response == nil {
			return value
		}
		clone := *response
		clone.Payload = adjustResponsesStreamResponseForClient(relayInfo, response.Payload)
		return &clone
	case dto.ResponsesStreamResponse:
		return adjustResponsesStreamResponseForClient(relayInfo, response)
	case *dto.ResponsesStreamResponse:
		if response == nil {
			return value
		}
		adjusted := adjustResponsesStreamResponseForClient(relayInfo, *response)
		return &adjusted
	default:
		return value
	}
}

func adjustResponsesStreamResponseForClient(relayInfo *relaycommon.RelayInfo, response dto.ResponsesStreamResponse) dto.ResponsesStreamResponse {
	if response.Response == nil || response.Response.Usage == nil {
		return response
	}
	usage, changed := AdjustCacheTokensForOpenAIClient(relayInfo, response.Response.Usage)
	if !changed {
		return response
	}
	responseClone := *response.Response
	responseClone.Usage = usage
	response.Response = &responseClone
	return response
}

func adjustClaudeResponse(relayInfo *relaycommon.RelayInfo, response *dto.ClaudeResponse) (*dto.ClaudeResponse, bool) {
	if response == nil {
		return response, false
	}

	clone := *response
	changed := false
	if response.Usage != nil {
		usage, usageChanged := AdjustCacheTokensForClaudeClient(relayInfo, response.Usage)
		if usageChanged {
			clone.Usage = usage
			changed = true
		}
	}
	if response.Message != nil && response.Message.Usage != nil {
		usage, usageChanged := AdjustCacheTokensForClaudeClient(relayInfo, response.Message.Usage)
		if usageChanged {
			message := *response.Message
			message.Usage = usage
			clone.Message = &message
			changed = true
		}
	}
	if response.Delta != nil && response.Delta.Usage != nil {
		usage, usageChanged := AdjustCacheTokensForClaudeClient(relayInfo, response.Delta.Usage)
		if usageChanged {
			delta := *response.Delta
			delta.Usage = usage
			clone.Delta = &delta
			changed = true
		}
	}
	return &clone, changed
}

func adjustBillingUsage(policy cacheTokenPolicy, usage *dto.BillingUsage) (*dto.BillingUsage, bool) {
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	adjusted := dto.CloneBillingUsage(usage)
	changed := false
	switch {
	case adjusted.OpenAIUsage != nil && hasOpenAICacheRead(adjusted.OpenAIUsage):
		scaleOpenAICacheRead(adjusted.OpenAIUsage, policy.factor)
		changed = true
	case adjusted.ClaudeUsage != nil && adjusted.ClaudeUsage.CacheReadInputTokens > 0:
		reportedTokens := adjusted.ClaudeUsage.CacheReadInputTokens
		adjusted.ClaudeUsage.CacheReadInputTokens = scaleCacheTokenCount(reportedTokens, policy.factor)
		adjusted.ClaudeUsage.InputTokens += reportedTokens - adjusted.ClaudeUsage.CacheReadInputTokens
		adjusted.ClaudeUsage.CacheTokenFactorApplied = true
		changed = true
	case adjusted.GeminiUsageMetadata != nil && adjusted.GeminiUsageMetadata.CachedContentTokenCount > 0:
		adjusted.GeminiUsageMetadata.CachedContentTokenCount = scaleCacheTokenCount(adjusted.GeminiUsageMetadata.CachedContentTokenCount, policy.factor)
		adjusted.GeminiUsageMetadata.CacheTokenFactorApplied = true
		changed = true
	}
	if !changed {
		return usage, false
	}
	adjusted.CacheTokenFactorApplied = true
	return adjusted, true
}

func applyCacheTokenBillingFactor(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) (*dto.Usage, *cacheTokenAdjustment) {
	if openAIUsageUsesUnadjustedAudioAccounting(relayInfo, usage) {
		return usage, nil
	}
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() || !hasOpenAICacheRead(usage) {
		return usage, nil
	}

	adjusted := cloneUsage(usage)
	reportedTokens := primaryOpenAICacheRead(usage)
	scaleOpenAICacheRead(adjusted, policy.factor)
	billedTokens := primaryOpenAICacheRead(adjusted)
	if usageSemanticFromUsage(relayInfo, usage) == dto.BillingUsageSemanticAnthropic &&
		!isLegacyOpenRouterClaudeBilling(relayInfo, usage) {
		adjusted.PromptTokens += reportedTokens - billedTokens
		adjusted.TotalTokens = adjusted.PromptTokens + adjusted.CompletionTokens
	}
	preserveOpenRouterInferredCacheCreation(relayInfo, usage, adjusted)
	adjusted.CacheTokenFactorApplied = true

	return adjusted, &cacheTokenAdjustment{
		ReportedTokens:  reportedTokens,
		BilledTokens:    billedTokens,
		Source:          policy.source,
		GroupFactor:     policy.groupFactor,
		ChannelFactor:   policy.channelFactor,
		EffectiveFactor: policy.factor.InexactFloat64(),
	}
}

func openAIUsageUsesUnadjustedAudioAccounting(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if relayInfo == nil || usage == nil {
		return false
	}
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeRealtime,
		relayconstant.RelayModeAudioSpeech,
		relayconstant.RelayModeAudioTranscription,
		relayconstant.RelayModeAudioTranslation:
		return true
	case relayconstant.RelayModeResponses:
		return strings.HasPrefix(relayInfo.OriginModelName, "gpt-4o-audio")
	}
	hasAudioTokens := usage.PromptTokensDetails.AudioTokens > 0 || usage.CompletionTokenDetails.AudioTokens > 0
	return hasAudioTokens && (ratio_setting.ContainsAudioRatio(relayInfo.OriginModelName) ||
		ratio_setting.ContainsAudioCompletionRatio(relayInfo.OriginModelName))
}

func preserveOpenRouterInferredCacheCreation(relayInfo *relaycommon.RelayInfo, rawUsage, adjustedUsage *dto.Usage) {
	if !isLegacyOpenRouterClaudeBilling(relayInfo, rawUsage) || rawUsage == nil || adjustedUsage == nil ||
		rawUsage.PromptTokensDetails.CacheCreationTokensTotal() != 0 ||
		relayInfo.PriceData.CacheCreationRatio == 1 || rawUsage.Cost == 0 || relayInfo.PriceData.UsePrice ||
		hasCustomModelRatio(relayInfo.GetBillingModelName(), relayInfo.PriceData.ModelRatio) {
		return
	}

	cacheCreationTokens := CalcOpenRouterCacheCreateTokens(*rawUsage, relayInfo.PriceData)
	ordinaryPromptTokens := rawUsage.PromptTokens - rawUsage.PromptTokensDetails.CachedTokens
	if cacheCreationTokens < 0 || ordinaryPromptTokens < cacheCreationTokens {
		return
	}
	adjustedUsage.PromptTokensDetails.CachedCreationTokens = cacheCreationTokens
}

func isLegacyOpenRouterClaudeBilling(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	return relayInfo != nil && relayInfo.ChannelMeta != nil && usage != nil &&
		relayInfo.ChannelType == constant.ChannelTypeOpenRouter &&
		usage.UsageSemantic == "" && usage.UsageSource == "" &&
		usageSemanticFromUsage(relayInfo, usage) == dto.BillingUsageSemanticAnthropic
}

func cloneUsage(usage *dto.Usage) *dto.Usage {
	if usage == nil {
		return nil
	}
	clone := *usage
	clone.BillingUsage = dto.CloneBillingUsage(usage.BillingUsage)
	clone.PromptTokensDetails = usage.PromptTokensDetails.Clone()
	if usage.InputTokensDetails != nil {
		inputDetails := usage.InputTokensDetails.Clone()
		clone.InputTokensDetails = &inputDetails
	}
	if usage.OutputTokensDetails != nil {
		outputDetails := *usage.OutputTokensDetails
		clone.OutputTokensDetails = &outputDetails
	}
	return &clone
}

func cloneClaudeUsage(usage *dto.ClaudeUsage) *dto.ClaudeUsage {
	if usage == nil {
		return nil
	}
	clone := *usage
	clone.BillingUsage = dto.CloneBillingUsage(usage.BillingUsage)
	if usage.CacheCreation != nil {
		cacheCreation := *usage.CacheCreation
		clone.CacheCreation = &cacheCreation
	}
	if usage.ServerToolUse != nil {
		serverToolUse := *usage.ServerToolUse
		clone.ServerToolUse = &serverToolUse
	}
	return &clone
}

func cloneGeminiUsageMetadata(usage *dto.GeminiUsageMetadata) *dto.GeminiUsageMetadata {
	if usage == nil {
		return nil
	}
	clone := *usage
	clone.BillingUsage = dto.CloneBillingUsage(usage.BillingUsage)
	clone.PromptTokensDetails = append([]dto.GeminiPromptTokensDetails(nil), usage.PromptTokensDetails...)
	clone.ToolUsePromptTokensDetails = append([]dto.GeminiPromptTokensDetails(nil), usage.ToolUsePromptTokensDetails...)
	clone.CandidatesTokensDetails = append([]dto.GeminiPromptTokensDetails(nil), usage.CandidatesTokensDetails...)
	return &clone
}

func hasOpenAICacheRead(usage *dto.Usage) bool {
	if usage == nil {
		return false
	}
	return usage.PromptTokensDetails.CachedTokens > 0 ||
		usage.PromptTokensDetails.CachedTokensDetails.HasTokens() ||
		usage.InputTokensDetails != nil && (usage.InputTokensDetails.CachedTokens > 0 || usage.InputTokensDetails.CachedTokensDetails.HasTokens()) ||
		usage.PromptCacheHitTokens > 0
}

func primaryOpenAICacheRead(usage *dto.Usage) int {
	if usage == nil {
		return 0
	}
	if usage.PromptTokensDetails.CachedTokens > 0 {
		return usage.PromptTokensDetails.CachedTokens
	}
	if usage.InputTokensDetails != nil && usage.InputTokensDetails.CachedTokens > 0 {
		return usage.InputTokensDetails.CachedTokens
	}
	return usage.PromptCacheHitTokens
}

func scaleOpenAICacheRead(usage *dto.Usage, factor decimal.Decimal) {
	if usage == nil {
		return
	}
	scaleInputCachedTokens(&usage.PromptTokensDetails, factor)
	if usage.InputTokensDetails != nil {
		scaleInputCachedTokens(usage.InputTokensDetails, factor)
	}
	if usage.PromptCacheHitTokens > 0 {
		usage.PromptCacheHitTokens = scaleCacheTokenCount(usage.PromptCacheHitTokens, factor)
	}
	usage.CacheTokenFactorApplied = true
}

func scaleInputCachedTokens(details *dto.InputTokenDetails, factor decimal.Decimal) {
	if details == nil {
		return
	}
	details.CachedTokens = scaleCacheTokenCount(details.CachedTokens, factor)
	if details.CachedTokensDetails == nil {
		return
	}
	details.CachedTokensDetails.TextTokens = scaleOptionalCacheTokenCount(details.CachedTokensDetails.TextTokens, factor)
	details.CachedTokensDetails.ImageTokens = scaleOptionalCacheTokenCount(details.CachedTokensDetails.ImageTokens, factor)
	details.CachedTokensDetails.AudioTokens = scaleOptionalCacheTokenCount(details.CachedTokensDetails.AudioTokens, factor)
}

func scaleOptionalCacheTokenCount(tokens *int, factor decimal.Decimal) *int {
	if tokens == nil {
		return nil
	}
	scaled := scaleCacheTokenCount(*tokens, factor)
	return &scaled
}

func scaleCacheTokenCount(tokens int, factor decimal.Decimal) int {
	if tokens <= 0 {
		return tokens
	}
	return common.QuotaFromDecimal(decimal.NewFromInt(int64(tokens)).Mul(factor).Floor())
}

type jsonIntPatch struct {
	path  string
	value int
}

func usageJSONPath(prefix, field string) string {
	if prefix == "" {
		return field
	}
	return prefix + "." + field
}

func inputCachedTokens(details *dto.InputTokenDetails) int {
	if details == nil {
		return 0
	}
	return details.CachedTokens
}

func cachedTokenDetailPatches(prefix string, details *dto.CachedTokenDetails) []jsonIntPatch {
	if details == nil {
		return nil
	}
	patches := make([]jsonIntPatch, 0, 3)
	for _, entry := range []struct {
		name  string
		value *int
	}{
		{name: "text_tokens", value: details.TextTokens},
		{name: "image_tokens", value: details.ImageTokens},
		{name: "audio_tokens", value: details.AudioTokens},
	} {
		if entry.value != nil {
			patches = append(patches, jsonIntPatch{path: usageJSONPath(prefix, entry.name), value: *entry.value})
		}
	}
	return patches
}

func applyExistingJSONIntPatches(data []byte, patches []jsonIntPatch) ([]byte, error) {
	var err error
	for _, patch := range patches {
		if !ojson.GetBytes(data, patch.path).Exists() {
			continue
		}
		data, err = ojson.SetBytes(data, patch.path, patch.value)
		if err != nil {
			return nil, err
		}
	}
	return data, nil
}

func appendCacheTokenAdjustmentForLog(other *model.LogOther, adjustment *cacheTokenAdjustment) {
	if other == nil || adjustment == nil {
		return
	}
	other.SetAdmin("cache_token_adjustment", map[string]any{
		"reported_tokens":  adjustment.ReportedTokens,
		"billed_tokens":    adjustment.BilledTokens,
		"source":           adjustment.Source,
		"group_factor":     adjustment.GroupFactor,
		"channel_factor":   adjustment.ChannelFactor,
		"effective_factor": adjustment.EffectiveFactor,
	})
}
