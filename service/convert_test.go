package service

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResponseConverterFacades(t *testing.T) {
	cache5m, cache1h := NormalizeCacheCreationSplit(10, 3, 2)
	assert.Equal(t, 8, cache5m)
	assert.Equal(t, 2, cache1h)

	chatResp := &dto.OpenAITextResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.OpenAITextResponseChoice{
			{
				Message: dto.Message{
					Role:    "assistant",
					Content: "hello",
				},
				FinishReason: "stop",
			},
		},
	}

	claudeResp := ResponseOpenAI2Claude(chatResp, &relaycommon.RelayInfo{})
	require.NotNil(t, claudeResp)
	assert.Equal(t, "message", claudeResp.Type)

	geminiResp := ResponseOpenAI2Gemini(chatResp, &relaycommon.RelayInfo{})
	require.NotNil(t, geminiResp)
	require.Len(t, geminiResp.Candidates, 1)
}

func TestStreamResponseConverterFacades(t *testing.T) {
	info := &relaycommon.RelayInfo{
		SendResponseCount: 1,
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
	streamResp := &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_1",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: ptrValue("hello"),
				},
			},
		},
	}

	claudeResponses := StreamResponseOpenAI2Claude(streamResp, info)
	require.NotEmpty(t, claudeResponses)

	geminiResp := StreamResponseOpenAI2Gemini(streamResp, &relaycommon.RelayInfo{})
	require.NotNil(t, geminiResp)
	require.Len(t, geminiResp.Candidates, 1)
}

func TestRequestConverterFacadeAcceptsTypedNilRelayInfo(t *testing.T) {
	for _, target := range []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatGemini} {
		t.Run(string(target), func(t *testing.T) {
			var info *relaycommon.RelayInfo
			request := &dto.GeneralOpenAIRequest{
				Model: "test-model",
				Messages: []dto.Message{
					{Role: "user", Content: "hello"},
				},
			}

			result, err := ConvertRequest(nil, info, target, request)

			require.NoError(t, err)
			require.NotNil(t, result)
			assert.Equal(t, target, result.To)
		})
	}
}

func TestStreamResponseConverterFacadesAcceptTypedNilRelayInfo(t *testing.T) {
	var info *relaycommon.RelayInfo
	streamResp := &dto.ChatCompletionsStreamResponse{
		Id:    "chatcmpl_typed_nil",
		Model: "gpt-test",
		Choices: []dto.ChatCompletionsStreamResponseChoice{
			{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{
					Content: ptrValue("hello"),
				},
			},
		},
	}

	claudeResponses := StreamResponseOpenAI2Claude(streamResp, info)
	require.NotEmpty(t, claudeResponses)
	assert.Equal(t, "content_block_start", claudeResponses[0].Type)

	geminiResp := StreamResponseOpenAI2Gemini(streamResp, info)
	require.NotNil(t, geminiResp)
	require.Len(t, geminiResp.Candidates, 1)
	assert.Zero(t, geminiResp.UsageMetadata.PromptTokenCount)
}

func TestResponseConvertersAdjustNonClaudeMessagesCacheUsage(t *testing.T) {
	factor := 0.5
	newRelayInfo := func() *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			RelayFormat:            types.RelayFormatClaude,
			RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI},
			OriginModelName:        "deepseek-v4-1-flash-1017",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "deepseek-v4-1-flash-261017",
				ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
			},
		}
	}
	newUsage := func() dto.Usage {
		return dto.Usage{
			PromptTokens:        1000,
			CompletionTokens:    10,
			TotalTokens:         1010,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600},
		}
	}

	t.Run("non-stream", func(t *testing.T) {
		response := &dto.OpenAITextResponse{
			Id:    "chatcmpl_1",
			Model: "deepseek-v4-1-flash-261017",
			Choices: []dto.OpenAITextResponseChoice{{
				Message:      dto.Message{Role: "assistant", Content: "hello"},
				FinishReason: "stop",
			}},
			Usage: newUsage(),
		}

		result, err := ConvertResponse(nil, newRelayInfo(), types.RelayFormatClaude, response)

		require.NoError(t, err)
		converted, ok := result.Value.(*dto.ClaudeResponse)
		require.True(t, ok)
		require.NotNil(t, converted.Usage)
		assert.Equal(t, 300, converted.Usage.CacheReadInputTokens)
		assert.Equal(t, 700, converted.Usage.InputTokens)
		assert.Equal(t, 1000, converted.Usage.InputTokens+converted.Usage.CacheReadInputTokens)
		assert.Nil(t, converted.Usage.BillingUsage)
		assert.Equal(t, 600, response.Usage.PromptTokensDetails.CachedTokens)
	})

	t.Run("non-stream cache creation", func(t *testing.T) {
		usage := newUsage()
		usage.PromptTokensDetails.CachedCreationTokens = 100
		response := &dto.OpenAITextResponse{
			Id:    "chatcmpl_1",
			Model: "deepseek-v4-1-flash-261017",
			Choices: []dto.OpenAITextResponseChoice{{
				Message:      dto.Message{Role: "assistant", Content: "hello"},
				FinishReason: "stop",
			}},
			Usage: usage,
		}

		result, err := ConvertResponse(nil, newRelayInfo(), types.RelayFormatClaude, response)

		require.NoError(t, err)
		converted, ok := result.Value.(*dto.ClaudeResponse)
		require.True(t, ok)
		require.NotNil(t, converted.Usage)
		assert.Equal(t, 300, converted.Usage.CacheReadInputTokens)
		assert.Equal(t, 100, converted.Usage.CacheCreationInputTokens)
		assert.Equal(t, 600, converted.Usage.InputTokens)
		assert.Equal(t, 1000, converted.Usage.InputTokens+converted.Usage.CacheReadInputTokens+converted.Usage.CacheCreationInputTokens)
		assert.Equal(t, 600, response.Usage.PromptTokensDetails.CachedTokens)
		assert.Equal(t, 100, response.Usage.PromptTokensDetails.CachedCreationTokens)
	})

	t.Run("stream", func(t *testing.T) {
		info := newRelayInfo()
		info.SendResponseCount = 1
		response := &dto.ChatCompletionsStreamResponse{
			Id:    "chatcmpl_1",
			Model: "deepseek-v4-1-flash-261017",
			Choices: []dto.ChatCompletionsStreamResponseChoice{{
				Delta: dto.ChatCompletionsStreamResponseChoiceDelta{Role: "assistant"},
			}},
			Usage: ptrValue(newUsage()),
		}

		result, err := ConvertStreamResponse(nil, info, types.RelayFormatClaude, response)

		require.NoError(t, err)
		converted, ok := result.Value.([]*dto.ClaudeResponse)
		require.True(t, ok)
		require.NotEmpty(t, converted)
		require.NotNil(t, converted[0].Message)
		require.NotNil(t, converted[0].Message.Usage)
		assert.Equal(t, 300, converted[0].Message.Usage.CacheReadInputTokens)
		assert.Equal(t, 700, converted[0].Message.Usage.InputTokens)
		assert.Nil(t, converted[0].Message.Usage.BillingUsage)
		assert.Equal(t, 600, response.Usage.PromptTokensDetails.CachedTokens)
		require.NotNil(t, info.ClaudeConvertInfo)
		require.NotNil(t, info.ClaudeConvertInfo.Usage)
		assert.Equal(t, 600, info.ClaudeConvertInfo.Usage.PromptTokensDetails.CachedTokens)

		info.SendResponseCount = 2
		usageOnlyResponse := &dto.ChatCompletionsStreamResponse{
			Id:      "chatcmpl_1",
			Model:   "deepseek-v4-1-flash-261017",
			Choices: []dto.ChatCompletionsStreamResponseChoice{},
			Usage:   ptrValue(newUsage()),
		}
		result, err = ConvertStreamResponse(nil, info, types.RelayFormatClaude, usageOnlyResponse)
		require.NoError(t, err)
		converted, ok = result.Value.([]*dto.ClaudeResponse)
		require.True(t, ok)
		var messageDelta *dto.ClaudeResponse
		for _, event := range converted {
			if event.Type == "message_delta" {
				messageDelta = event
				break
			}
		}
		require.NotNil(t, messageDelta)
		require.NotNil(t, messageDelta.Usage)
		assert.Equal(t, 300, messageDelta.Usage.CacheReadInputTokens)
		assert.Equal(t, 700, messageDelta.Usage.InputTokens)
		assert.Nil(t, messageDelta.Usage.BillingUsage)
		assert.Equal(t, 600, usageOnlyResponse.Usage.PromptTokensDetails.CachedTokens)
		assert.Equal(t, 600, info.ClaudeConvertInfo.Usage.PromptTokensDetails.CachedTokens)
	})
}

func TestNonClaudeMessagesProductionAlignmentMatchesSettlement(t *testing.T) {
	factor := 0.99
	info := &relaycommon.RelayInfo{
		RelayFormat:            types.RelayFormatClaude,
		RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI},
		OriginModelName:        "deepseek-v4-1-flash-1017",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "deepseek-v4-1-flash-261017",
			ChannelSetting: dto.ChannelSettings{
				CacheTokenFactor:    &factor,
				CacheTokenBlockSize: 128,
				CacheTokenMinimum:   128,
			},
		},
	}
	response := &dto.OpenAITextResponse{
		Id:    "chatcmpl_production",
		Model: "deepseek-v4-1-flash-261017",
		Choices: []dto.OpenAITextResponseChoice{{
			Message:      dto.Message{Role: "assistant", Content: "ok"},
			FinishReason: "stop",
		}},
		Usage: dto.Usage{
			PromptTokens:        93390,
			CompletionTokens:    387,
			TotalTokens:         93777,
			PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 92032},
		},
	}

	result, err := ConvertResponse(nil, info, types.RelayFormatClaude, response)

	require.NoError(t, err)
	converted, ok := result.Value.(*dto.ClaudeResponse)
	require.True(t, ok)
	require.NotNil(t, converted.Usage)
	assert.Equal(t, 91008, converted.Usage.CacheReadInputTokens)
	assert.Equal(t, 2382, converted.Usage.InputTokens)
	assert.Equal(t, 93390, converted.Usage.InputTokens+converted.Usage.CacheReadInputTokens)
	assert.Nil(t, converted.Usage.BillingUsage)

	settlementUsage, adjustment := applyCacheTokenBillingFactor(info, &response.Usage)
	require.NotNil(t, adjustment)
	assert.Equal(t, converted.Usage.CacheReadInputTokens, settlementUsage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 92032, adjustment.ReportedTokens)
	assert.Equal(t, 91008, adjustment.BilledTokens)
	assert.Equal(t, 92032, response.Usage.PromptTokensDetails.CachedTokens)

	adjustedAgain := AdjustCacheTokensForClientResponse(info, converted)
	assert.Same(t, converted, adjustedAgain)
}

func TestResponseConvertersSkipAnthropicSemanticsWrappedAsOpenAI(t *testing.T) {
	factor := 0.5
	newRelayInfo := func() *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			RelayFormat:            types.RelayFormatClaude,
			RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAI},
			OriginModelName:        "private-model-alias",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "private-upstream-alias",
				ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
			},
		}
	}
	tests := []struct {
		name  string
		usage dto.Usage
	}{
		{
			name: "explicit Anthropic semantic",
			usage: dto.Usage{
				PromptTokens:        400,
				CompletionTokens:    10,
				TotalTokens:         1010,
				UsageSemantic:       dto.BillingUsageSemanticAnthropic,
				PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 600},
			},
		},
		{
			name: "legacy Claude cache creation fields",
			usage: dto.Usage{
				PromptTokens:                1100,
				CompletionTokens:            10,
				TotalTokens:                 1110,
				ClaudeCacheCreation5mTokens: 100,
				PromptTokensDetails: dto.InputTokenDetails{
					CachedTokens:         600,
					CachedCreationTokens: 100,
				},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info := newRelayInfo()
			response := &dto.OpenAITextResponse{
				Id:    "chatcmpl_anthropic",
				Model: "private-upstream-alias",
				Choices: []dto.OpenAITextResponseChoice{{
					Message:      dto.Message{Role: "assistant", Content: "ok"},
					FinishReason: "stop",
				}},
				Usage: test.usage,
			}

			result, err := ConvertResponse(nil, info, types.RelayFormatClaude, response)

			require.NoError(t, err)
			converted, ok := result.Value.(*dto.ClaudeResponse)
			require.True(t, ok)
			require.NotNil(t, converted.Usage)
			assert.Equal(t, 600, converted.Usage.CacheReadInputTokens)
			settlementUsage, adjustment := applyCacheTokenBillingFactor(info, &response.Usage)
			assert.Same(t, &response.Usage, settlementUsage)
			assert.Nil(t, adjustment)
		})
	}
}

func TestStatefulResponsesToClaudeAdjustsTerminalUsage(t *testing.T) {
	factor := 0.5
	newRelayInfo := func() *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			RelayFormat:            types.RelayFormatClaude,
			RequestConversionChain: []types.RelayFormat{types.RelayFormatClaude, types.RelayFormatOpenAIResponses},
			OriginModelName:        "deepseek-v4-1-flash-1017",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "deepseek-v4-1-flash-261017",
				ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
			},
		}
	}
	newUsage := func() *dto.Usage {
		return &dto.Usage{
			InputTokens:        1000,
			OutputTokens:       10,
			TotalTokens:        1010,
			InputTokensDetails: &dto.InputTokenDetails{CachedTokens: 600},
		}
	}

	t.Run("completed chunk", func(t *testing.T) {
		info := newRelayInfo()
		state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatClaude, relayconvert.ResponseStreamOptions{
			ID:    "resp_1",
			Model: "deepseek-v4-1-flash-261017",
		})
		require.NoError(t, err)
		event := &dto.ResponsesStreamResponse{
			Type: "response.completed",
			Response: &dto.OpenAIResponsesResponse{
				ID:    "resp_1",
				Model: "deepseek-v4-1-flash-261017",
				Usage: newUsage(),
			},
		}

		results, err := ConvertStreamResponseChunk(nil, info, state, event)

		require.NoError(t, err)
		messageDelta := findClaudeResponseResult(results, "message_delta")
		require.NotNil(t, messageDelta)
		require.NotNil(t, messageDelta.Usage)
		assert.Equal(t, 300, messageDelta.Usage.CacheReadInputTokens)
		assert.Equal(t, 700, messageDelta.Usage.InputTokens)
		assert.Nil(t, messageDelta.Usage.BillingUsage)
		assert.Equal(t, 600, event.Response.Usage.InputTokensDetails.CachedTokens)
		require.NotNil(t, state.Usage())
		assert.Equal(t, 600, state.Usage().PromptTokensDetails.CachedTokens)
	})

	t.Run("finalizer", func(t *testing.T) {
		info := newRelayInfo()
		state, err := relayconvert.NewResponseStreamState(types.RelayFormatOpenAIResponses, types.RelayFormatClaude, relayconvert.ResponseStreamOptions{
			ID:    "resp_1",
			Model: "deepseek-v4-1-flash-261017",
		})
		require.NoError(t, err)
		rawUsage := newUsage()
		state.SetUsage(relayconvert.UsageFromResponsesUsage(rawUsage))

		results, err := FinalizeStreamResponse(nil, info, state)

		require.NoError(t, err)
		messageDelta := findClaudeResponseResult(results, "message_delta")
		require.NotNil(t, messageDelta)
		require.NotNil(t, messageDelta.Usage)
		assert.Equal(t, 300, messageDelta.Usage.CacheReadInputTokens)
		assert.Equal(t, 700, messageDelta.Usage.InputTokens)
		assert.Nil(t, messageDelta.Usage.BillingUsage)
		assert.Equal(t, 600, rawUsage.InputTokensDetails.CachedTokens)
		assert.Equal(t, 600, state.Usage().PromptTokensDetails.CachedTokens)
	})
}

func findClaudeResponseResult(results []relayconvert.ResponseResult, responseType string) *dto.ClaudeResponse {
	for _, result := range results {
		response, ok := result.Value.(*dto.ClaudeResponse)
		if ok && response != nil && response.Type == responseType {
			return response
		}
	}
	return nil
}

func ptrValue[T any](value T) *T {
	return &value
}
