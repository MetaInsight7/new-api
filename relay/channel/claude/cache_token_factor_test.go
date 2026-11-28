package claude

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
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

func TestHandleStreamResponseDataAdjustsPatchedMessageDeltaUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)

	factor := 0.5
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelSetting: dto.ChannelSettings{CacheTokenFactor: &factor},
		},
		StreamStatus: relaycommon.NewStreamStatus(),
	}
	claudeInfo := &ClaudeResponseInfo{Usage: &dto.Usage{
		PromptTokens: 100,
		PromptTokensDetails: dto.InputTokenDetails{
			CachedTokens:         30,
			CachedCreationTokens: 50,
		},
	}}

	apiErr := HandleStreamResponseData(
		context,
		info,
		claudeInfo,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7},"vendor_meta":{"trace_id":"trace_001"}}`,
	)

	require.Nil(t, apiErr)
	assert.Contains(t, recorder.Body.String(), `"input_tokens":115`)
	assert.Contains(t, recorder.Body.String(), `"cache_read_input_tokens":15`)
	assert.Contains(t, recorder.Body.String(), `"cache_creation_input_tokens":50`)
	assert.Contains(t, recorder.Body.String(), `"trace_id":"trace_001"`)
}
