package openai

import (
	"testing"

	"github.com/MoeForge/moego/ojson"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cacheTokenFactorRelayInfo(factor float64) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
}

func TestAdjustOpenAIStreamDataForClientHandlesCompatibleCacheFields(t *testing.T) {
	tests := []struct {
		name        string
		channelType int
		data        string
		path        string
	}{
		{
			name:        "Moonshot choice usage",
			channelType: constant.ChannelTypeMoonshot,
			data:        `{"id":"chatcmpl_1","usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010},"choices":[{"usage":{"cached_tokens":600}}]}`,
			path:        "choices.0.usage.cached_tokens",
		},
		{
			name:        "llama timings",
			channelType: constant.ChannelTypeOpenAI,
			data:        `{"id":"chatcmpl_1","timings":{"cache_n":600}}`,
			path:        "timings.cache_n",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			info := cacheTokenFactorRelayInfo(0.5)
			info.ChannelType = test.channelType

			adjusted, err := adjustOpenAIStreamDataForClient(info, test.data)
			require.NoError(t, err)
			assert.Equal(t, int64(300), ojson.Get(adjusted, test.path).Int())
		})
	}
}

func TestAdjustOpenAIStreamDataForClient(t *testing.T) {
	data := `{"id":"chatcmpl_1","usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_tokens_details":{"cached_tokens":600}}}`

	adjusted, err := adjustOpenAIStreamDataForClient(cacheTokenFactorRelayInfo(0.5), data)
	require.NoError(t, err)

	var response dto.ChatCompletionsStreamResponse
	require.NoError(t, common.UnmarshalJsonStr(adjusted, &response))
	require.NotNil(t, response.Usage)
	assert.Equal(t, 300, response.Usage.PromptTokensDetails.CachedTokens)
	assert.Equal(t, 1000, response.Usage.PromptTokens)
	assert.Equal(t, 1010, response.Usage.TotalTokens)
}

func TestAdjustOpenAIStreamDataForClientReclassifiesDeepSeekCacheMiss(t *testing.T) {
	data := `{"id":"chatcmpl_1","usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_cache_hit_tokens":600,"prompt_cache_miss_tokens":400}}`
	info := cacheTokenFactorRelayInfo(0.5)
	info.ChannelType = constant.ChannelTypeDeepSeek

	adjusted, err := adjustOpenAIStreamDataForClient(info, data)
	require.NoError(t, err)

	assert.Equal(t, int64(300), ojson.Get(adjusted, "usage.prompt_cache_hit_tokens").Int())
	assert.Equal(t, int64(700), ojson.Get(adjusted, "usage.prompt_cache_miss_tokens").Int())
}

func TestAdjustResponsesStreamDataForClientPreservesParsedUsage(t *testing.T) {
	data := `{"type":"response.completed","response":{"usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010,"input_tokens_details":{"cached_tokens":600}}}}`
	var event dto.ResponsesStreamResponse
	require.NoError(t, common.UnmarshalJsonStr(data, &event))

	adjusted, err := adjustResponsesStreamDataForClient(cacheTokenFactorRelayInfo(0.5), event, data)
	require.NoError(t, err)

	var clientEvent dto.ResponsesStreamResponse
	require.NoError(t, common.UnmarshalJsonStr(adjusted, &clientEvent))
	require.NotNil(t, clientEvent.Response)
	require.NotNil(t, clientEvent.Response.Usage)
	require.NotNil(t, clientEvent.Response.Usage.InputTokensDetails)
	assert.Equal(t, 300, clientEvent.Response.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, 1000, clientEvent.Response.Usage.InputTokens)
	assert.Equal(t, 600, event.Response.Usage.InputTokensDetails.CachedTokens)
}
