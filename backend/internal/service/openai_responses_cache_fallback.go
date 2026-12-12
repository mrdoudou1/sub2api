package service

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// addOpenAIResponsesCacheFallback supplies a cache hint, not a response-cache
// lookup. A client-supplied key remains authoritative, and generated keys are
// separate for each gateway credential and mapped upstream model.
func addOpenAIResponsesCacheFallback(c *gin.Context, body []byte, model string, apiKeyID int64) ([]byte, string) {
	model = canonicalizeOpenAIModelAliasSpelling(strings.ToLower(strings.TrimSpace(model)))
	if apiKeyID <= 0 || !isGPTTextResponsesCacheModel(model) {
		return body, ""
	}
	existing := gjson.GetBytes(body, "prompt_cache_key")
	if existing.Exists() && existing.Type != gjson.Null && (existing.Type != gjson.String || strings.TrimSpace(existing.Str) != "") {
		return body, ""
	}

	kind, seed := "session", explicitOpenAIHeaderSessionID(c)
	if seed == "" {
		conversation := gjson.GetBytes(body, "conversation")
		if conversation.IsObject() {
			conversation = conversation.Get("id")
		}
		if conversation.Type == gjson.String {
			kind, seed = "conversation", strings.TrimSpace(conversation.Str)
		}
	}
	if seed == "" {
		// A model-only seed would pool unrelated agents sharing one API key.
		// Without a session ID, require a user/input anchor and reuse the
		// existing stable-prefix digest (instructions, tools, first user input).
		// Avoid scanning unusually large inline data and unanchored continuations.
		if len(body) > 2<<20 || gjson.GetBytes(body, "previous_response_id").String() != "" || !hasOpenAIResponsesCacheInputAnchor(gjson.GetBytes(body, "input")) {
			return body, ""
		}
		kind = "prefix"
		_, seed = deriveOpenAIBodySessionHashes(body, false)
		if seed == "" {
			return body, ""
		}
	}
	// Quote each value to prevent ambiguous boundaries. Do not emit the original
	// session identifier, request text, or gateway API key to the upstream.
	digest := sha256.Sum256([]byte(fmt.Sprintf("responses-prompt-cache-v1:%d:%q:%q:%q", apiKeyID, model, kind, seed)))
	key := fmt.Sprintf("sub2_gpt_%x", digest[:24])
	updated, err := sjson.SetBytes(body, "prompt_cache_key", key)
	if err != nil {
		return body, ""
	}
	return updated, key
}

// The caller already selected the native Responses protocol. Match the GPT
// text family instead of maintaining a list of model versions, while excluding
// standalone endpoints that do not use Responses text prompt caching.
func isGPTTextResponsesCacheModel(model string) bool {
	if !strings.HasPrefix(model, "gpt-") || IsGPTImageGenerationModel(model) {
		return false
	}
	switch model {
	case "gpt-", "gpt-image":
		return false
	}
	for _, part := range strings.Split(model, "-")[1:] {
		switch part {
		case "audio", "realtime", "tts", "transcribe", "transcription", "embedding", "moderation":
			return false
		}
	}
	return true
}

func hasOpenAIResponsesCacheInputAnchor(input gjson.Result) bool {
	if input.Type == gjson.String {
		return strings.TrimSpace(input.Str) != ""
	}
	if !input.IsArray() {
		return false
	}
	found := false
	input.ForEach(func(_, item gjson.Result) bool {
		switch item.Get("role").String() {
		case "user":
			content := item.Get("content")
			found = (content.Type == gjson.String && strings.TrimSpace(content.Str) != "") || (content.IsArray() && strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(content.Raw, "["), "]")) != "")
			return false // Match the seed extractor's first user item.
		case "system", "developer":
			return true
		default:
			if item.Get("type").String() == "input_text" {
				found = strings.TrimSpace(item.Get("text").Str) != ""
				return false
			}
		}
		return true
	})
	return found
}
