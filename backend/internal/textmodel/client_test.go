package textmodel

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestComplete(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer private-key" {
			t.Errorf("unexpected method or authorization")
		}
		var request struct {
			Model    string `json:"model"`
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Model != "test-model" || len(request.Messages) != 2 || request.Messages[0].Content != "system" || request.Messages[1].Content != "user" {
			t.Errorf("unexpected request shape")
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":" answer "}}]}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "private-key", "test-model", time.Second)
	answer, err := client.Complete(context.Background(), "system", "user")
	if err != nil || answer != "answer" {
		t.Fatalf("Complete() = %q, %v", answer, err)
	}
}

func TestCompleteRequiresConfig(t *testing.T) {
	client := NewClient("", "", "", time.Second)
	if client.Configured() {
		t.Fatal("empty client must not be configured")
	}
	if _, err := client.Complete(context.Background(), "system", "user"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestCompleteDoesNotExposeErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"private-credential"}`))
	}))
	defer server.Close()
	client := NewClient(server.URL, "private-key", "test-model", time.Second)
	if _, err := client.Complete(context.Background(), "system", "user"); err == nil || err.Error() != "text model returned HTTP 401" {
		t.Fatalf("unexpected error: %v", err)
	}
}
