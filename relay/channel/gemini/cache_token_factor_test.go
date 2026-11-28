package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdjustGeminiResponseDataForClient(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	data := []byte(`{"candidates":[],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":10,"totalTokenCount":1010,"cachedContentTokenCount":600}}`)
	var response dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal(data, &response))

	adjusted, err := adjustGeminiResponseDataForClient(info, &response, data)
	require.NoError(t, err)

	var clientResponse dto.GeminiChatResponse
	require.NoError(t, common.Unmarshal(adjusted, &clientResponse))
	assert.Equal(t, 300, clientResponse.UsageMetadata.CachedContentTokenCount)
	assert.Equal(t, 1000, clientResponse.UsageMetadata.PromptTokenCount)
	assert.Equal(t, 1010, clientResponse.UsageMetadata.TotalTokenCount)
	assert.Equal(t, 600, response.UsageMetadata.CachedContentTokenCount)
}
