package openai

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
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
