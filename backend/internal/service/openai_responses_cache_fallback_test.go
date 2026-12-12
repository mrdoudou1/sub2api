package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesCacheFallbackIdentity(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	base := `{"model":"gpt-6.3-astra","instructions":"Agent A","input":[{"role":"user","content":"first question"}]}`
	next := `{"model":"gpt-6.3-astra","instructions":"Agent A","input":[{"role":"user","content":"first question"},{"role":"assistant","content":"answer"},{"role":"user","content":"next question"}]}`
	keyFor := func(body, model string, apiKeyID int64) string {
		t.Helper()
		out, key := addOpenAIResponsesCacheFallback(c, []byte(body), model, apiKeyID)
		if key != "" {
			require.Equal(t, key, gjson.GetBytes(out, "prompt_cache_key").Str)
			require.LessOrEqual(t, len(key), 64)
		} else {
			require.Equal(t, body, string(out))
		}
		return key
	}
	model := "gpt-6.3-astra"
	key := keyFor(base, model, 101)
	require.NotEmpty(t, key)
	require.Equal(t, key, keyFor(next, model, 101))
	require.NotEqual(t, key, keyFor(base, model, 102))
	require.NotEqual(t, key, keyFor(base, "gpt-6.2-sol", 101))
	require.NotEqual(t, key, keyFor(strings.Replace(base, "Agent A", "Agent B", 1), model, 101))
	require.NotEqual(t, key, keyFor(strings.Replace(base, "first question", "different session", 1), model, 101))
	require.Empty(t, keyFor(base, "deepseek-v4-pro", 101))
	require.Empty(t, keyFor(base, "gpt-image-2", 101))
	require.Empty(t, keyFor(base, "gpt-4o-mini-transcribe", 101))
	require.Empty(t, keyFor(base, "gpt-4o-realtime-preview", 101))
	for _, gptModel := range []string{"gpt-4o", "gpt-4.1-mini", "gpt-5.4", "gpt-6.2-sol", "gpt-6.3-astra", "gpt-future-text-model"} {
		require.NotEmpty(t, keyFor(base, gptModel, 101), gptModel)
	}
	require.Empty(t, keyFor(base, model, 0))
	require.Empty(t, keyFor(`{"model":"gpt-6.3-astra","input":[]}`, model, 101))
	require.Empty(t, keyFor(`{"model":"gpt-6.3-astra","input":"next","previous_response_id":"resp_abc"}`, model, 101))
	require.Empty(t, keyFor(`{"model":"gpt-6.3-astra","input":"x","prompt_cache_key":"client-key"}`, model, 101))
	require.Empty(t, keyFor(`{"model":"gpt-6.3-astra","input":"x","prompt_cache_key":42}`, model, 101))
	require.NotEmpty(t, keyFor(`{"model":"gpt-6.3-astra","input":"x","prompt_cache_key":""}`, model, 101))
	require.NotEmpty(t, keyFor(`{"model":"gpt-6.3-astra","input":"x","prompt_cache_key":null}`, model, 101))
	require.Equal(t, keyFor(`{"input":"x","conversation":"conv_1"}`, model, 101), keyFor(`{"input":"y","conversation":{"id":"conv_1"}}`, model, 101))
	c.Request.Header.Set("X-Session-Id", "a-stable-client-session")
	sessionKey := keyFor(base, model, 101)
	require.NotEmpty(t, sessionKey)
	require.NotEqual(t, key, sessionKey)
	require.Equal(t, sessionKey, keyFor(`{"input":"different text","previous_response_id":"resp_abc"}`, model, 101))
	c.Request.Header.Set("X-Session-Id", "a-different-client-session")
	require.NotEqual(t, sessionKey, keyFor(base, model, 101))
}

func TestOpenAIResponsesCacheFallbackForward(t *testing.T) {
	for _, passthrough := range []bool{false, true} {
		name := "normal"
		if passthrough {
			name = "passthrough"
		}
		t.Run(name, func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Security.URLAllowlist.Enabled = false
			upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":1,"output_tokens":2}}`))}}
			svc := &OpenAIGatewayService{cfg: cfg, httpUpstream: upstream}
			account := &Account{ID: 4, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://example.com"},
				Extra:       map[string]any{"openai_responses_supported": true, "openai_passthrough": passthrough}}
			require.Equal(t, passthrough, account.IsOpenAIPassthroughEnabled())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			c.Set("api_key", &APIKey{ID: 101})
			result, err := svc.Forward(context.Background(), c, account, []byte(`{"model":"gpt-6.3-astra","input":"a test prompt","stream":false}`))
			require.NoError(t, err)
			require.NotNil(t, result)
			require.True(t, strings.HasPrefix(gjson.GetBytes(upstream.lastBody, "prompt_cache_key").Str, "sub2_gpt_"), "outbound field must reach the upstream")
		})
	}
}
