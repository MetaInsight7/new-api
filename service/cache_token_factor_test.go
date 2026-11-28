package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setCacheTokenFactorsForTest(t *testing.T, factors string) {
	t.Helper()
	original := ratio_setting.GroupCacheTokenFactor2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupCacheTokenFactorByJSONString(original))
	})
	require.NoError(t, ratio_setting.UpdateGroupCacheTokenFactorByJSONString(factors))
}

func TestApplyCacheTokenBillingFactorChannelOverridesGroup(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.8}`)

	channelFactor := 0.5
	textTokens := 300
	imageTokens := 200
	inputCachedTokens := 500
	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 600,
			CachedTokensDetails: &dto.CachedTokenDetails{
				TextTokens:  &textTokens,
				ImageTokens: &imageTokens,
			},
		},
		InputTokensDetails: &dto.InputTokenDetails{CachedTokens: inputCachedTokens},
	}
	info := &relaycommon.RelayInfo{
		UsingGroup: "vip",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &channelFactor},
		},
	}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	require.NotSame(t, usage, adjusted)
	require.NotNil(t, adjustment)
	assert.Equal(t, cacheTokenFactorSourceChannel, adjustment.Source)
	assert.Equal(t, 600, adjustment.ReportedTokens)
	assert.Equal(t, 300, adjustment.BilledTokens)
	assert.InDelta(t, 0.5, adjustment.EffectiveFactor, 1e-12)
	require.NotNil(t, adjustment.GroupFactor)
	assert.InDelta(t, 0.8, *adjustment.GroupFactor, 1e-12)
	require.NotNil(t, adjustment.ChannelFactor)
	assert.InDelta(t, 0.5, *adjustment.ChannelFactor, 1e-12)
	assert.Equal(t, 300, adjusted.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 150, *adjusted.PromptTokensDetails.CachedTokensDetails.TextTokens)
	assert.Equal(t, 100, *adjusted.PromptTokensDetails.CachedTokensDetails.ImageTokens)
	assert.Equal(t, 250, adjusted.InputTokensDetails.CachedTokens)
	assert.Equal(t, 1000, adjusted.PromptTokens)

	assert.Equal(t, 600, usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 300, *usage.PromptTokensDetails.CachedTokensDetails.TextTokens)
	assert.Equal(t, 500, usage.InputTokensDetails.CachedTokens)
}

func TestApplyCacheTokenBillingFactorExplicitChannelOneOverridesGroup(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.8}`)

	channelFactor := 1.0
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600}}
	info := &relaycommon.RelayInfo{
		UsingGroup: "vip",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &channelFactor},
		},
	}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestApplyCacheTokenBillingFactorInheritsGroup(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.8}`)

	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600}}
	adjusted, adjustment := applyCacheTokenBillingFactor(&relaycommon.RelayInfo{UsingGroup: "vip"}, usage)

	require.NotNil(t, adjustment)
	assert.Equal(t, cacheTokenFactorSourceGroup, adjustment.Source)
	assert.Equal(t, 480, adjusted.PromptTokensDetails.CachedTokens)
}

func TestApplyCacheTokenBillingFactorReclassifiesAnthropicCacheRead(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"deepseek":0.99}`)

	usage := &dto.Usage{
		PromptTokens:     20,
		CompletionTokens: 5,
		TotalTokens:      25,
		UsageSemantic:    dto.BillingUsageSemanticAnthropic,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 303,
		},
	}
	info := &relaycommon.RelayInfo{UsingGroup: "deepseek"}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	require.NotNil(t, adjustment)
	assert.Equal(t, 299, adjusted.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 24, adjusted.PromptTokens)
	assert.Equal(t, 29, adjusted.TotalTokens)
	assert.Equal(t, 20, usage.PromptTokens)
	assert.Equal(t, 303, usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, adjustment.ReportedTokens-adjustment.BilledTokens, adjusted.PromptTokens-usage.PromptTokens)
	assert.Equal(t, usage.PromptTokens+usage.PromptTokensDetails.CachedTokens, adjusted.PromptTokens+adjusted.PromptTokensDetails.CachedTokens)
}

func TestClientUsageAdjustmentsPreserveRawUsageAndAreIdempotent(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	info := &relaycommon.RelayInfo{UsingGroup: "vip"}

	t.Run("OpenAI", func(t *testing.T) {
		raw := &dto.Usage{
			PromptTokens:        1000,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600},
		}
		raw.BillingUsage = dto.NewOpenAIChatBillingUsage(raw)

		adjusted, changed := AdjustCacheTokensForOpenAIClient(info, raw)
		require.True(t, changed)
		assert.Equal(t, 300, adjusted.PromptTokensDetails.CachedTokens)
		assert.Equal(t, 1000, adjusted.PromptTokens)
		assert.Equal(t, 300, adjusted.BillingUsage.OpenAIUsage.PromptTokensDetails.CachedTokens)
		assert.Equal(t, 600, raw.PromptTokensDetails.CachedTokens)
		assert.Equal(t, 600, raw.BillingUsage.OpenAIUsage.PromptTokensDetails.CachedTokens)

		second, changedAgain := AdjustCacheTokensForOpenAIClient(info, adjusted)
		assert.False(t, changedAgain)
		assert.Same(t, adjusted, second)
	})

	t.Run("Claude", func(t *testing.T) {
		raw := &dto.ClaudeUsage{InputTokens: 20, CacheReadInputTokens: 300, OutputTokens: 5}
		raw.BillingUsage = dto.NewClaudeMessagesBillingUsage(raw)

		adjusted, changed := AdjustCacheTokensForClaudeClient(info, raw)
		require.True(t, changed)
		assert.Equal(t, 170, adjusted.InputTokens)
		assert.Equal(t, 150, adjusted.CacheReadInputTokens)
		assert.Equal(t, 170, adjusted.BillingUsage.ClaudeUsage.InputTokens)
		assert.Equal(t, 150, adjusted.BillingUsage.ClaudeUsage.CacheReadInputTokens)
		assert.Equal(t, 20, raw.InputTokens)
		assert.Equal(t, 300, raw.CacheReadInputTokens)
		assert.Equal(t, 320, adjusted.InputTokens+adjusted.CacheReadInputTokens)
	})

	t.Run("Gemini", func(t *testing.T) {
		raw := &dto.GeminiUsageMetadata{PromptTokenCount: 1000, CachedContentTokenCount: 600}
		raw.BillingUsage = dto.NewGeminiChatBillingUsage(raw)

		adjusted, changed := AdjustCacheTokensForGeminiClient(info, raw)
		require.True(t, changed)
		assert.Equal(t, 300, adjusted.CachedContentTokenCount)
		assert.Equal(t, 1000, adjusted.PromptTokenCount)
		assert.Equal(t, 300, adjusted.BillingUsage.GeminiUsageMetadata.CachedContentTokenCount)
		assert.Equal(t, 600, raw.CachedContentTokenCount)
	})
}

func TestApplyCacheTokenBillingFactorUsesDefaults(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{}`)

	usage := &dto.Usage{PromptTokens: 100, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 80}}
	adjusted, adjustment := applyCacheTokenBillingFactor(&relaycommon.RelayInfo{UsingGroup: "default"}, usage)

	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestCacheTokenAdjustmentEnabledHonorsChannelIdentityOverride(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	one := 1.0

	assert.True(t, CacheTokenAdjustmentEnabled(&relaycommon.RelayInfo{UsingGroup: "vip"}))
	assert.False(t, CacheTokenAdjustmentEnabled(&relaycommon.RelayInfo{
		UsingGroup: "vip",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &one},
		},
	}))
}

func TestCacheTokenPolicySnapshotKeepsResponseAndSettlementConsistent(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	info := &relaycommon.RelayInfo{
		UsingGroup:  "vip",
		ChannelMeta: &relaycommon.ChannelMeta{},
	}

	assert.True(t, CacheTokenAdjustmentEnabled(info))
	require.NoError(t, ratio_setting.UpdateGroupCacheTokenFactorByJSONString(`{"vip":0.25}`))

	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 100}}
	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	require.NotNil(t, adjustment)
	assert.Equal(t, 50, adjusted.PromptTokensDetails.CachedTokens)
	assert.InDelta(t, 0.5, adjustment.EffectiveFactor, 1e-12)
}
