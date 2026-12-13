package textmodel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEvidenceTextAndVisionUseSeparateCredentials(t *testing.T) {
	var requests []struct {
		Model, Key string
		Image      bool
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Content any `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		_, image := body.Messages[1].Content.([]any)
		requests = append(requests, struct {
			Model, Key string
			Image      bool
		}{body.Model, r.Header.Get("Authorization"), image})
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"提取结果"}}]}`))
	}))
	defer upstream.Close()
	analyzer := &EvidenceAnalyzer{Text: NewClient(upstream.URL, "text-key", "text-model", time.Second), Vision: NewClient(upstream.URL, "vision-key", "vision-model", time.Second)}
	if _, err := analyzer.AnalyzeText(context.Background(), "可疑材料原文"); err != nil {
		t.Fatal(err)
	}
	if _, err := analyzer.AnalyzeImage(context.Background(), "image/png", []byte("image")); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || requests[0].Key != "Bearer text-key" || requests[0].Image || requests[1].Key != "Bearer vision-key" || !requests[1].Image || requests[1].Model != "vision-model" {
		t.Fatalf("evidence models were mixed: %#v", requests)
	}
	analyzer.Vision = nil
	if _, err := analyzer.AnalyzeImage(context.Background(), "image/png", []byte("image")); err == nil || !strings.Contains(err.Error(), "未配置视觉模型") || len(requests) != 2 {
		t.Fatal("text model received image request")
	}
}
