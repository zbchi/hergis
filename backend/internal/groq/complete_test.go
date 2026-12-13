package groq

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCompleteUsesDirectChatEndpoint(t *testing.T) {
	var seenModel string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer private-key" {
			t.Errorf("unexpected request: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var input struct {
			Model    string `json:"model"`
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		seenModel = input.Model
		if len(input.Messages) != 2 || input.Messages[0].Role != "system" || input.Messages[1].Role != "user" {
			t.Errorf("unexpected message roles: %#v", input.Messages)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"reply\":\"ok\"}"}}]}`))
	}))
	defer upstream.Close()
	client := NewClient("private-key", "", time.Second)
	client.SetAgentModel("test-text-model")
	client.SetAnalysisURL(upstream.URL + "/chat/completions")
	got, err := client.Complete(context.Background(), "system", "user")
	if err != nil || got != `{"reply":"ok"}` || seenModel != "test-text-model" {
		t.Fatalf("complete: got=%q model=%q err=%v", got, seenModel, err)
	}
}
