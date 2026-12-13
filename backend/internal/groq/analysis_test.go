package groq

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAnalyzeTextUsesGroqChatCompletions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/openai/v1/chat/completions" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing auth header")
		}
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if body.Model != "meta-llama/llama-4-scout-17b-16e-instruct" {
			t.Errorf("unexpected model: %s", body.Model)
		}
		if len(body.Messages) != 1 || !strings.Contains(body.Messages[0].Content, "聊天记录中的可疑转账") {
			t.Errorf("unexpected content: %#v", body.Messages)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "疑似要求先行转账。"}}}})
	}))
	defer server.Close()
	client := NewClient("test-key", server.URL+"/openai/v1/audio/transcriptions", time.Second)
	result, err := client.AnalyzeText(context.Background(), "聊天记录中的可疑转账")
	if err != nil {
		t.Fatal(err)
	}
	if result != "疑似要求先行转账。" {
		t.Fatalf("unexpected result %q", result)
	}
}

func TestAnalyzeImageSendsDataURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		messages := body["messages"].([]any)
		content := messages[0].(map[string]any)["content"].([]any)
		image := content[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
		if !strings.HasPrefix(image, "data:image/png;base64,") {
			t.Errorf("unexpected image URL: %s", image)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "截图显示对方要求转账。"}}}})
	}))
	defer server.Close()
	client := NewClient("test-key", server.URL+"/audio/transcriptions", time.Second)
	result, err := client.AnalyzeImage(context.Background(), "image/png", []byte("png"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "要求转账") {
		t.Fatalf("unexpected result %q", result)
	}
}
