package service

import (
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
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
	default:
		return value
	}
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
	policy := resolveCacheTokenPolicy(relayInfo)
	if usage == nil || usage.CacheTokenFactorApplied || policy.isIdentity() || !hasOpenAICacheRead(usage) {
		return usage, nil
	}

	adjusted := cloneUsage(usage)
	reportedTokens := primaryOpenAICacheRead(usage)
	scaleOpenAICacheRead(adjusted, policy.factor)
	billedTokens := primaryOpenAICacheRead(adjusted)
	if usageSemanticFromUsage(relayInfo, usage) == dto.BillingUsageSemanticAnthropic {
		adjusted.PromptTokens += reportedTokens - billedTokens
		adjusted.TotalTokens = adjusted.PromptTokens + adjusted.CompletionTokens
	}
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
	return int(decimal.NewFromInt(int64(tokens)).Mul(factor).Floor().IntPart())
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
