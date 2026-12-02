package service

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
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

func TestApplyCacheTokenBillingFactorSkipsAnthropicCacheRead(t *testing.T) {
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

	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestApplyCacheTokenBillingFactorAllowsNonClaudeMessagesConvertedToOpenAI(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		RelayFormat:            relaytypes.RelayFormatClaude,
		RequestConversionChain: []relaytypes.RelayFormat{relaytypes.RelayFormatClaude, relaytypes.RelayFormatOpenAI},
		OriginModelName:        "deepseek-v4-1-flash-1017",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "deepseek-v4-1-flash-261017",
			ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	usage := &dto.Usage{
		PromptTokens:        1000,
		CompletionTokens:    10,
		TotalTokens:         1010,
		PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600},
	}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	require.NotNil(t, adjustment)
	assert.True(t, CacheTokenAdjustmentEnabled(info))
	assert.Equal(t, 300, adjusted.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 1000, adjusted.PromptTokens)
	assert.Equal(t, 600, usage.PromptTokensDetails.CachedTokens)
}

func TestAdjustCacheTokensForClientResponseSkipsAnthropicClaudeUsage(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		RelayFormat:            relaytypes.RelayFormatClaude,
		RequestConversionChain: []relaytypes.RelayFormat{relaytypes.RelayFormatClaude, relaytypes.RelayFormatOpenAI},
		OriginModelName:        "private-model-alias",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "private-upstream-alias",
			ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	usage := &dto.ClaudeUsage{InputTokens: 400, CacheReadInputTokens: 600, OutputTokens: 10}
	usage.BillingUsage = dto.NewClaudeMessagesBillingUsage(usage)
	response := &dto.ClaudeResponse{Type: "message", Usage: usage}

	adjusted := AdjustCacheTokensForClientResponse(info, response)

	clientResponse, ok := adjusted.(*dto.ClaudeResponse)
	require.True(t, ok)
	require.NotSame(t, response, clientResponse)
	require.NotNil(t, clientResponse.Usage)
	assert.Nil(t, clientResponse.Usage.BillingUsage)
	require.NotNil(t, response.Usage.BillingUsage)
	assert.Equal(t, 600, response.Usage.CacheReadInputTokens)
	assert.Equal(t, 400, response.Usage.InputTokens)
	wire, err := common.Marshal(clientResponse)
	require.NoError(t, err)
	assert.NotContains(t, string(wire), `"billing_usage"`)
}

func TestApplyCacheTokenBillingFactorSkipsLegacyClaudeDerivedUsage(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	usage := &dto.Usage{
		PromptTokens:     62,
		CompletionTokens: 95,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens: 3544,
		},
		ClaudeCacheCreation5mTokens: 586,
	}
	info := &relaycommon.RelayInfo{
		UsingGroup:      "vip",
		RelayFormat:     relaytypes.RelayFormatOpenAI,
		OriginModelName: "legacy-model-alias",
	}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestCacheTokenFactorSkipsClaudeModelsOnOpenAICompatibleChannels(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600}}

	tests := []struct {
		name string
		info *relaycommon.RelayInfo
	}{
		{
			name: "origin model",
			info: &relaycommon.RelayInfo{
				UsingGroup:      "vip",
				RelayFormat:     relaytypes.RelayFormatOpenAI,
				OriginModelName: "anthropic/claude-sonnet-4-6",
			},
		},
		{
			name: "mapped upstream model",
			info: &relaycommon.RelayInfo{
				UsingGroup:      "vip",
				RelayFormat:     relaytypes.RelayFormatOpenAI,
				OriginModelName: "private-model-alias",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "claude-opus-4-6",
				},
			},
		},
		{
			name: "Bedrock-style mapped upstream model",
			info: &relaycommon.RelayInfo{
				UsingGroup:      "vip",
				RelayFormat:     relaytypes.RelayFormatOpenAI,
				OriginModelName: "private-model-alias",
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName: "us.anthropic.claude-sonnet-4-6-v1:0",
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			adjusted, adjustment := applyCacheTokenBillingFactor(test.info, usage)

			assert.False(t, CacheTokenAdjustmentEnabled(test.info))
			assert.Same(t, usage, adjusted)
			assert.Nil(t, adjustment)
		})
	}
}

func TestApplyCacheTokenBillingFactorUsesChannelAlignmentPolicy(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.95}`)
	info := &relaycommon.RelayInfo{
		UsingGroup: "vip",
		ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: dto.ChannelSettings{
			CacheTokenBlockSize: 128,
			CacheTokenMinimum:   1024,
		}},
	}

	tests := []struct {
		name     string
		reported int
		want     int
	}{
		{name: "aligned blocks", reported: 4096, want: 3840},
		{name: "rounds down to the previous block", reported: 1152, want: 1024},
		{name: "drops values below the minimum", reported: 1024, want: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: test.reported}}
			adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

			require.NotNil(t, adjustment)
			assert.Equal(t, test.want, adjusted.PromptTokensDetails.CachedTokens)
			assert.Equal(t, 128, adjustment.BlockSize)
			assert.Equal(t, 1024, adjustment.Minimum)
		})
	}
}

func TestCacheTokenAlignmentKeepsCachedTokenDetailsConsistent(t *testing.T) {
	factor := 0.95
	textTokens := 3072
	imageTokens := 1024
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{
		CachedTokens: 4096,
		CachedTokensDetails: &dto.CachedTokenDetails{
			TextTokens:  &textTokens,
			ImageTokens: &imageTokens,
		},
	}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: dto.ChannelSettings{
		CacheTokenFactor:    &factor,
		CacheTokenBlockSize: 128,
		CacheTokenMinimum:   1024,
	}}}

	adjusted, changed := AdjustCacheTokensForOpenAIClient(info, usage)

	require.True(t, changed)
	require.NotNil(t, adjusted.PromptTokensDetails.CachedTokensDetails)
	require.NotNil(t, adjusted.PromptTokensDetails.CachedTokensDetails.TextTokens)
	require.NotNil(t, adjusted.PromptTokensDetails.CachedTokensDetails.ImageTokens)
	assert.Equal(t, 3840, adjusted.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 3840, *adjusted.PromptTokensDetails.CachedTokensDetails.TextTokens+*adjusted.PromptTokensDetails.CachedTokensDetails.ImageTokens)
	assert.Equal(t, 4096, usage.PromptTokensDetails.CachedTokens)
}

func TestCacheTokenAlignmentNeverIncreasesCachedTokenDetails(t *testing.T) {
	factor := 0.991
	textTokens := 50
	imageTokens := 50
	audioTokens := 1
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{
		CachedTokens: 101,
		CachedTokensDetails: &dto.CachedTokenDetails{
			TextTokens:  &textTokens,
			ImageTokens: &imageTokens,
			AudioTokens: &audioTokens,
		},
	}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelSetting: dto.ChannelSettings{
		CacheTokenFactor: &factor,
	}}}

	adjusted, changed := AdjustCacheTokensForOpenAIClient(info, usage)

	require.True(t, changed)
	details := adjusted.PromptTokensDetails.CachedTokensDetails
	require.NotNil(t, details)
	require.NotNil(t, details.TextTokens)
	require.NotNil(t, details.ImageTokens)
	require.NotNil(t, details.AudioTokens)
	assert.Equal(t, 100, adjusted.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 50, *details.TextTokens)
	assert.Equal(t, 49, *details.ImageTokens)
	assert.Equal(t, 1, *details.AudioTokens)
	assert.Equal(t, 100, *details.TextTokens+*details.ImageTokens+*details.AudioTokens)
	assert.Equal(t, 50, textTokens)
	assert.Equal(t, 50, imageTokens)
	assert.Equal(t, 1, audioTokens)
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

	t.Run("Anthropic sidecar", func(t *testing.T) {
		raw := &dto.Usage{
			PromptTokens:        320,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 300},
			BillingUsage: dto.NewClaudeMessagesBillingUsage(&dto.ClaudeUsage{
				InputTokens:          20,
				CacheReadInputTokens: 300,
			}),
		}

		adjusted, changed := AdjustCacheTokensForOpenAIClient(info, raw)
		assert.False(t, changed)
		assert.Same(t, raw, adjusted)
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

func TestAdjustUsageDataForClientPreservesProviderExtensions(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}

	t.Run("OpenAI", func(t *testing.T) {
		data := []byte(`{"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_tokens_details":{"cached_tokens":600,"cached_tokens_details":{"text_tokens":400,"image_tokens":200}},"cost":0.42,"prompt_cache_hit_tokens":600,"prompt_cache_miss_tokens":400}}`)
		var payload struct {
			Usage dto.Usage `json:"usage"`
		}
		require.NoError(t, common.Unmarshal(data, &payload))

		adjusted, err := AdjustOpenAIUsageDataForClient(info, data, "usage", &payload.Usage)
		require.NoError(t, err)
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "usage.prompt_tokens_details.cached_tokens").Int())
		assert.Equal(t, int64(200), ojson.GetBytes(adjusted, "usage.prompt_tokens_details.cached_tokens_details.text_tokens").Int())
		assert.Equal(t, int64(100), ojson.GetBytes(adjusted, "usage.prompt_tokens_details.cached_tokens_details.image_tokens").Int())
		assert.Equal(t, "0.42", ojson.GetBytes(adjusted, "usage.cost").Raw)
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "usage.prompt_cache_hit_tokens").Int())
		assert.Equal(t, int64(700), ojson.GetBytes(adjusted, "usage.prompt_cache_miss_tokens").Int())
		assert.False(t, ojson.GetBytes(adjusted, "usage.input_tokens").Exists())
	})

	t.Run("OpenAI compatible cache fields", func(t *testing.T) {
		data := []byte(`{"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"cached_tokens":600,"vendor":"kept"},"choices":[{"usage":{"cached_tokens":600}}],"timings":{"cache_n":600}}`)
		usage := &dto.Usage{
			PromptTokens:        1000,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600},
		}

		adjusted, err := AdjustOpenAIUsageDataForClient(info, data, "usage", usage)
		require.NoError(t, err)
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "usage.cached_tokens").Int())
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "choices.0.usage.cached_tokens").Int())
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "timings.cache_n").Int())
		assert.Equal(t, "kept", ojson.GetBytes(adjusted, "usage.vendor").Str)
	})

	t.Run("Gemini", func(t *testing.T) {
		data := []byte(`{"usageMetadata":{"promptTokenCount":1000,"cachedContentTokenCount":600,"trafficType":"ON_DEMAND"}}`)
		var payload struct {
			Usage dto.GeminiUsageMetadata `json:"usageMetadata"`
		}
		require.NoError(t, common.Unmarshal(data, &payload))

		adjusted, err := AdjustGeminiUsageDataForClient(info, data, "usageMetadata", &payload.Usage)
		require.NoError(t, err)
		assert.Equal(t, int64(300), ojson.GetBytes(adjusted, "usageMetadata.cachedContentTokenCount").Int())
		assert.Equal(t, "ON_DEMAND", ojson.GetBytes(adjusted, "usageMetadata.trafficType").Str)
	})
}

func TestAdjustCacheTokensForOpenAIClientSkipsAudioAccounting(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeResponses,
		OriginModelName: "gpt-4o-audio-preview",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600}}

	adjusted, changed := AdjustCacheTokensForOpenAIClient(info, usage)

	assert.False(t, changed)
	assert.Same(t, usage, adjusted)
}

func TestApplyCacheTokenBillingFactorSkipsAudioAccountingFallback(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeAudioTranscription,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	usage := &dto.Usage{PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600}}

	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestCacheTokenFactorSkipsClaudeProtocol(t *testing.T) {
	setCacheTokenFactorsForTest(t, `{"vip":0.5}`)
	info := &relaycommon.RelayInfo{
		UsingGroup:              "vip",
		FinalRequestRelayFormat: relaytypes.RelayFormatClaude,
	}
	usage := &dto.Usage{
		PromptTokens:        2604,
		CompletionTokens:    383,
		TotalTokens:         2987,
		PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 2432},
	}
	adjusted, adjustment := applyCacheTokenBillingFactor(info, usage)

	assert.False(t, CacheTokenAdjustmentEnabled(info))
	assert.Same(t, usage, adjusted)
	assert.Nil(t, adjustment)
}

func TestAdjustCacheTokensForClientResponseHandlesResponsesConversionEvents(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	event := relayconvert.ChatToResponsesStreamEvent{
		Type: "response.completed",
		Payload: dto.ResponsesStreamResponse{
			Type: "response.completed",
			Response: &dto.OpenAIResponsesResponse{
				Usage: &dto.Usage{
					InputTokens:        1000,
					InputTokensDetails: &dto.InputTokenDetails{CachedTokens: 600},
				},
			},
		},
	}

	adjusted := AdjustCacheTokensForClientResponse(info, event).(relayconvert.ChatToResponsesStreamEvent)
	require.NotNil(t, adjusted.Payload.Response)
	require.NotNil(t, adjusted.Payload.Response.Usage)
	require.NotNil(t, adjusted.Payload.Response.Usage.InputTokensDetails)
	assert.Equal(t, 300, adjusted.Payload.Response.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, 600, event.Payload.Response.Usage.InputTokensDetails.CachedTokens)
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
