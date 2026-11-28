package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdjustResponsesWSUsageForClient(t *testing.T) {
	factor := 0.5
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
	body := []byte(`{"type":"response.completed","response":{"usage":{"input_tokens":1000,"output_tokens":10,"total_tokens":1010,"input_tokens_details":{"cached_tokens":600}}}}`)
	var event dto.ResponsesStreamResponse
	require.NoError(t, common.Unmarshal(body, &event))

	adjusted, err := adjustResponsesWSUsageForClient(info, &event, body)
	require.NoError(t, err)

	var clientEvent dto.ResponsesStreamResponse
	require.NoError(t, common.Unmarshal(adjusted, &clientEvent))
	require.NotNil(t, clientEvent.Response)
	require.NotNil(t, clientEvent.Response.Usage)
	require.NotNil(t, clientEvent.Response.Usage.InputTokensDetails)
	assert.Equal(t, 300, clientEvent.Response.Usage.InputTokensDetails.CachedTokens)
	assert.Equal(t, 600, event.Response.Usage.InputTokensDetails.CachedTokens)
}
