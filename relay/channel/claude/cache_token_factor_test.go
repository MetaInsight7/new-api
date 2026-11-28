package claude

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdjustClaudeStreamDataForClientReclassifiesCacheReads(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	data := `{"type":"message_start","message":{"usage":{"input_tokens":20,"cache_read_input_tokens":300,"output_tokens":5}}}`
	var response dto.ClaudeResponse
	require.NoError(t, common.UnmarshalJsonStr(data, &response))

	adjusted, err := adjustClaudeStreamDataForClient(info, &response, data)
	require.NoError(t, err)

	var clientResponse dto.ClaudeResponse
	require.NoError(t, common.UnmarshalJsonStr(adjusted, &clientResponse))
	require.NotNil(t, clientResponse.Message)
	require.NotNil(t, clientResponse.Message.Usage)
	assert.Equal(t, 170, clientResponse.Message.Usage.InputTokens)
	assert.Equal(t, 150, clientResponse.Message.Usage.CacheReadInputTokens)
	assert.Equal(t, 320, clientResponse.Message.Usage.InputTokens+clientResponse.Message.Usage.CacheReadInputTokens)
	assert.Equal(t, 20, response.Message.Usage.InputTokens)
	assert.Equal(t, 300, response.Message.Usage.CacheReadInputTokens)
}
