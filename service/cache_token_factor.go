package service

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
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
	blockSize     int
	minimum       int
	source        string
	groupFactor   *float64
	channelFactor *float64
}

type cacheTokenAdjustment struct {
	ReportedTokens  int
	BilledTokens    int
	BlockSize       int
	Minimum         int
	Source          string
	GroupFactor     *float64
	ChannelFactor   *float64
	EffectiveFactor float64
}

func resolveCacheTokenPolicy(relayInfo *relaycommon.RelayInfo) cacheTokenPolicy {
	policy := cacheTokenPolicy{
		factor:    decimal.NewFromInt(1),
		blockSize: 1,
		source:    cacheTokenFactorSourceDefault,
	}
	if relayInfo == nil || cacheTokenFactorDisabledForRequest(relayInfo) {
		return policy
	}
	if relayInfo.ChannelMeta != nil && relayInfo.CacheTokenPolicy != nil {
		snapshot := relayInfo.CacheTokenPolicy
		blockSize := snapshot.BlockSize
		if blockSize <= 0 {
			blockSize = 1
		}
		return cacheTokenPolicy{
			factor:        decimal.NewFromFloat(snapshot.EffectiveFactor),
			blockSize:     blockSize,
			minimum:       max(snapshot.Minimum, 0),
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
		policy.blockSize = relayInfo.ChannelSetting.EffectiveCacheTokenBlockSize()
		policy.minimum = relayInfo.ChannelSetting.EffectiveCacheTokenMinimum()
		relayInfo.CacheTokenPolicy = &relaycommon.CacheTokenFactorPolicySnapshot{
			EffectiveFactor: policy.factor.InexactFloat64(),
			BlockSize:       policy.blockSize,
			Minimum:         policy.minimum,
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

func cacheTokenFactorDisabledForRequest(relayInfo *relaycommon.RelayInfo) bool {
	if relayInfo == nil {
		return false
	}
	if relayInfo.GetFinalRequestRelayFormat() == relaytypes.RelayFormatClaude {
		return true
	}
	return isClaudeModelName(relayInfo.OriginModelName) || isClaudeModelName(relayInfo.GetUpstreamModelName())
}

func isClaudeModelName(modelName string) bool {
	return strings.Contains(strings.ToLower(modelName), "claude")
}

func cacheTokenFactorDisabledForUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	disabledForRequest := cacheTokenFactorDisabledForRequest(relayInfo)
	if disabledForRequest || usage == nil {
		return disabledForRequest
	}
	return openAIUsageUsesAnthropicSemantics(relayInfo, usage)
}

func billingUsageUsesAnthropicSemantics(usage *dto.BillingUsage) bool {
	return usage != nil && (usage.ClaudeUsage != nil ||
		strings.EqualFold(usage.Semantic, dto.BillingUsageSemanticAnthropic) ||
		strings.EqualFold(usage.Source, dto.BillingUsageSourceClaudeMessages))
}

func openAIUsageUsesAnthropicSemantics(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	return usage != nil && (isLegacyClaudeDerivedOpenAIUsage(relayInfo, usage) ||
		strings.EqualFold(usage.UsageSemantic, dto.BillingUsageSemanticAnthropic) ||
		billingUsageUsesAnthropicSemantics(usage.BillingUsage))
}

func billingUsageWrapsAnthropicSemantics(relayInfo *relaycommon.RelayInfo, usage *dto.BillingUsage) bool {
	return billingUsageUsesAnthropicSemantics(usage) ||
		usage != nil && openAIUsageUsesAnthropicSemantics(relayInfo, usage.OpenAIUsage)
}

func AdjustCacheTokensForOpenAIClient(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) (*dto.Usage, bool) {
	if cacheTokenFactorDisabledForUsage(relayInfo, usage) || openAIUsageUsesUnadjustedAudioAccounting(relayInfo, usage) {
		return usage, false
	}
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	outerHasCache := hasOpenAICacheRead(usage)
	adjustedBillingUsage, billingChanged := adjustBillingUsage(relayInfo, policy, usage.BillingUsage)
	if !outerHasCache && !billingChanged {
		return usage, false
	}

	adjusted := cloneUsage(usage)
	if outerHasCache {
		scaleOpenAICacheRead(adjusted, policy)
	}
	adjusted.BillingUsage = adjustedBillingUsage
	adjusted.CacheTokenFactorApplied = true
	return adjusted, true
}

func AdjustCacheTokensForGeminiClient(relayInfo *relaycommon.RelayInfo, usage *dto.GeminiUsageMetadata) (*dto.GeminiUsageMetadata, bool) {
	if cacheTokenFactorDisabledForRequest(relayInfo) || usage != nil && billingUsageWrapsAnthropicSemantics(relayInfo, usage.BillingUsage) {
		return usage, false
	}
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() {
		return usage, false
	}

	outerHasCache := usage.CachedContentTokenCount > 0
	adjustedBillingUsage, billingChanged := adjustBillingUsage(relayInfo, policy, usage.BillingUsage)
	if !outerHasCache && !billingChanged {
		return usage, false
	}

	adjusted := cloneGeminiUsageMetadata(usage)
	if outerHasCache {
		adjusted.CachedContentTokenCount = scaleCacheTokenCount(adjusted.CachedContentTokenCount, policy)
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
		if response == nil {
			return value
		}
		adjusted, changed := adjustClaudeResponseForClient(relayInfo, *response)
		if !changed {
			return value
		}
		return &adjusted
	case dto.ClaudeResponse:
		adjusted, _ := adjustClaudeResponseForClient(relayInfo, response)
		return adjusted
	case []*dto.ClaudeResponse:
		var adjustedResponses []*dto.ClaudeResponse
		for index, item := range response {
			if item == nil {
				continue
			}
			adjusted, changed := adjustClaudeResponseForClient(relayInfo, *item)
			if !changed {
				continue
			}
			if adjustedResponses == nil {
				adjustedResponses = append([]*dto.ClaudeResponse(nil), response...)
			}
			adjustedResponses[index] = &adjusted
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

func adjustClaudeResponseForClient(relayInfo *relaycommon.RelayInfo, response dto.ClaudeResponse) (dto.ClaudeResponse, bool) {
	changed := false
	if usage, usageChanged := prepareClaudeUsageForClient(relayInfo, response.Usage); usageChanged {
		response.Usage = usage
		changed = true
	}
	if response.Message != nil {
		if usage, usageChanged := prepareClaudeUsageForClient(relayInfo, response.Message.Usage); usageChanged {
			message := *response.Message
			message.Usage = usage
			response.Message = &message
			changed = true
		}
	}
	return response, changed
}

func prepareClaudeUsageForClient(relayInfo *relaycommon.RelayInfo, usage *dto.ClaudeUsage) (*dto.ClaudeUsage, bool) {
	adjusted, changed := adjustCacheTokensForClaudeClient(relayInfo, usage)
	if adjusted == nil || adjusted.BillingUsage == nil {
		return adjusted, changed
	}
	if !changed {
		clone := *adjusted
		adjusted = &clone
	}
	adjusted.BillingUsage = nil
	return adjusted, true
}

func adjustCacheTokensForClaudeClient(relayInfo *relaycommon.RelayInfo, usage *dto.ClaudeUsage) (*dto.ClaudeUsage, bool) {
	if usage == nil || usage.CacheReadInputTokens <= 0 || cacheTokenFactorDisabledForRequest(relayInfo) ||
		billingUsageWrapsAnthropicSemantics(relayInfo, usage.BillingUsage) {
		return usage, false
	}

	policy := resolveCacheTokenPolicy(relayInfo)
	if policy.isIdentity() {
		return usage, false
	}
	adjustedBillingUsage, billingChanged := adjustBillingUsage(relayInfo, policy, usage.BillingUsage)
	if !billingChanged {
		return usage, false
	}

	adjustedCacheRead := scaleCacheTokenCount(usage.CacheReadInputTokens, policy)
	cacheReadReduction := usage.CacheReadInputTokens - adjustedCacheRead
	if cacheReadReduction <= 0 || usage.InputTokens < 0 || usage.InputTokens > math.MaxInt-cacheReadReduction {
		return usage, false
	}

	adjusted := *usage
	adjusted.InputTokens += cacheReadReduction
	adjusted.CacheReadInputTokens = adjustedCacheRead
	adjusted.BillingUsage = adjustedBillingUsage
	return &adjusted, true
}

func adjustBillingUsage(relayInfo *relaycommon.RelayInfo, policy cacheTokenPolicy, usage *dto.BillingUsage) (*dto.BillingUsage, bool) {
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() ||
		cacheTokenFactorDisabledForRequest(relayInfo) || billingUsageWrapsAnthropicSemantics(relayInfo, usage) {
		return usage, false
	}

	adjusted := dto.CloneBillingUsage(usage)
	changed := false
	switch {
	case adjusted.OpenAIUsage != nil && hasOpenAICacheRead(adjusted.OpenAIUsage):
		scaleOpenAICacheRead(adjusted.OpenAIUsage, policy)
		changed = true
	case adjusted.GeminiUsageMetadata != nil && adjusted.GeminiUsageMetadata.CachedContentTokenCount > 0:
		adjusted.GeminiUsageMetadata.CachedContentTokenCount = scaleCacheTokenCount(adjusted.GeminiUsageMetadata.CachedContentTokenCount, policy)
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
	if cacheTokenFactorDisabledForUsage(relayInfo, usage) || openAIUsageUsesUnadjustedAudioAccounting(relayInfo, usage) {
		return usage, nil
	}
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() || !hasOpenAICacheRead(usage) {
		return usage, nil
	}

	adjusted := cloneUsage(usage)
	reportedTokens := primaryOpenAICacheRead(usage)
	scaleOpenAICacheRead(adjusted, policy)
	billedTokens := primaryOpenAICacheRead(adjusted)
	adjusted.CacheTokenFactorApplied = true

	return adjusted, &cacheTokenAdjustment{
		ReportedTokens:  reportedTokens,
		BilledTokens:    billedTokens,
		BlockSize:       policy.blockSize,
		Minimum:         policy.minimum,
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

func scaleOpenAICacheRead(usage *dto.Usage, policy cacheTokenPolicy) {
	if usage == nil {
		return
	}
	scaleInputCachedTokens(&usage.PromptTokensDetails, policy)
	if usage.InputTokensDetails != nil {
		scaleInputCachedTokens(usage.InputTokensDetails, policy)
	}
	if usage.PromptCacheHitTokens > 0 {
		usage.PromptCacheHitTokens = scaleCacheTokenCount(usage.PromptCacheHitTokens, policy)
	}
	usage.CacheTokenFactorApplied = true
}

func scaleInputCachedTokens(details *dto.InputTokenDetails, policy cacheTokenPolicy) {
	if details == nil {
		return
	}
	reportedTokens := details.CachedTokens
	details.CachedTokens = scaleCacheTokenCount(reportedTokens, policy)
	if details.CachedTokensDetails == nil {
		return
	}
	scaleCachedTokenDetails(details.CachedTokensDetails, reportedTokens, details.CachedTokens, policy)
}

func scaleCachedTokenDetails(details *dto.CachedTokenDetails, reportedTotal, adjustedTotal int, policy cacheTokenPolicy) {
	type allocation struct {
		value     *int
		reported  int
		remainder decimal.Decimal
	}

	values := []*int{details.TextTokens, details.ImageTokens, details.AudioTokens}
	allocations := make([]allocation, 0, len(values))
	remainingReported := reportedTotal
	detailsMatchTotal := reportedTotal > 0
	for _, value := range values {
		if value == nil || *value <= 0 {
			continue
		}
		allocations = append(allocations, allocation{value: value, reported: *value})
		if detailsMatchTotal {
			if *value > remainingReported {
				detailsMatchTotal = false
			} else {
				remainingReported -= *value
			}
		}
	}
	if reportedTotal <= 0 {
		for _, item := range allocations {
			*item.value = scaleCacheTokenCount(item.reported, policy)
		}
		return
	}
	detailsMatchTotal = detailsMatchTotal && remainingReported == 0

	adjustedDetailTotal := int64(0)
	for index := range allocations {
		item := &allocations[index]
		exact := decimal.NewFromInt(int64(item.reported)).
			Mul(decimal.NewFromInt(int64(adjustedTotal))).
			Div(decimal.NewFromInt(int64(reportedTotal)))
		scaled := min(common.QuotaFromDecimal(exact.Floor()), item.reported)
		*item.value = scaled
		item.remainder = exact.Sub(decimal.NewFromInt(int64(scaled)))
		adjustedDetailTotal += int64(scaled)
	}
	if !detailsMatchTotal {
		return
	}

	remaining := int64(adjustedTotal) - adjustedDetailTotal
	sort.SliceStable(allocations, func(left, right int) bool {
		return allocations[left].remainder.GreaterThan(allocations[right].remainder)
	})
	for remaining > 0 {
		progressed := false
		for index := range allocations {
			item := &allocations[index]
			if *item.value >= item.reported {
				continue
			}
			(*item.value)++
			remaining--
			progressed = true
			if remaining == 0 {
				break
			}
		}
		if !progressed {
			break
		}
	}
}

func scaleCacheTokenCount(tokens int, policy cacheTokenPolicy) int {
	if tokens <= 0 {
		return tokens
	}
	scaled := common.QuotaFromDecimal(decimal.NewFromInt(int64(tokens)).Mul(policy.factor).Floor())
	if policy.blockSize > 1 {
		scaled -= scaled % policy.blockSize
	}
	if scaled < policy.minimum {
		return 0
	}
	return scaled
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
		"block_size":       adjustment.BlockSize,
		"minimum":          adjustment.Minimum,
		"source":           adjustment.Source,
		"group_factor":     adjustment.GroupFactor,
		"channel_factor":   adjustment.ChannelFactor,
		"effective_factor": adjustment.EffectiveFactor,
	})
}
