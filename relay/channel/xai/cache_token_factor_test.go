package xai

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func xAICacheTokenFactorInfo(factor float64) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "grok-test",
			ChannelSetting:    dto.ChannelSettings{CacheTokenFactor: &factor},
		},
	}
}

func TestXAIHandlerAdjustsClientCacheTokensWithoutMutatingBillingUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	responseBody := `{"id":"chatcmpl_1","object":"chat.completion","model":"grok-test","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_tokens_details":{"cached_tokens":600}}}`
	response := &http.Response{Body: io.NopCloser(strings.NewReader(responseBody))}

	usage, apiErr := xAIHandler(context, xAICacheTokenFactorInfo(0.5), response)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 600, usage.PromptTokensDetails.CachedTokens)
	var clientResponse ChatCompletionResponse
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &clientResponse))
	require.NotNil(t, clientResponse.Usage)
	assert.Equal(t, 300, clientResponse.Usage.PromptTokensDetails.CachedTokens)
}

func TestXAIStreamHandlerAdjustsClientCacheTokensWithoutMutatingBillingUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	oldStreamingTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 300
	t.Cleanup(func() {
		constant.StreamingTimeout = oldStreamingTimeout
	})
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	chunk := `{"id":"chatcmpl_1","object":"chat.completion.chunk","model":"grok-test","choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":10,"total_tokens":1010,"prompt_tokens_details":{"cached_tokens":600}}}`
	response := &http.Response{
		Body: io.NopCloser(bytes.NewBufferString("data: " + chunk + "\n\ndata: [DONE]\n\n")),
	}

	usage, apiErr := xAIStreamHandler(context, xAICacheTokenFactorInfo(0.5), response)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, 600, usage.PromptTokensDetails.CachedTokens)
	var clientUsage *dto.Usage
	for line := range strings.SplitSeq(recorder.Body.String(), "\n") {
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: ")
		if !ok || data == "[DONE]" {
			continue
		}
		var event dto.ChatCompletionsStreamResponse
		if err := common.UnmarshalJsonStr(data, &event); err == nil && event.Usage != nil {
			clientUsage = event.Usage
		}
	}
	require.NotNil(t, clientUsage)
	assert.Equal(t, 300, clientUsage.PromptTokensDetails.CachedTokens)
}
