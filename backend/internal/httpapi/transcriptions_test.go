package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
	"shieldagent/backend/internal/cases"
	"shieldagent/backend/internal/groq"
)

type stubTranscriber struct {
	configured bool
	text       string
	called     bool
	err        error
}

func (s *stubTranscriber) Configured() bool { return s.configured }
func (s *stubTranscriber) Transcribe(_ context.Context, _, _ string, _ []byte) (string, error) {
	s.called = true
	return s.text, s.err
}

func TestTranscribeAudio(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	transcriber := &stubTranscriber{configured: true, text: "有人让我提供验证码。"}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, transcriber)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "voice.webm")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("audio data"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/transcriptions", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	server.Handler().ServeHTTP(record, request)
	if record.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", record.Code, record.Body.String())
	}
	var result map[string]string
	if err := json.Unmarshal(record.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["text"] != transcriber.text || !transcriber.called {
		t.Fatalf("unexpected transcription result: %#v", result)
	}
}

func TestTranscribeAudioRejectsUnsupportedFormat(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, &stubTranscriber{configured: true})
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_, _ = writer.CreateFormFile("file", "malware.exe")
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/transcriptions", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	server.Handler().ServeHTTP(record, request)
	if record.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415, got %d", record.Code)
	}
}

func TestTranscribeAudioRequiresConfiguration(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, nil)
	request := httptest.NewRequest(http.MethodPost, "/api/transcriptions", nil)
	record := httptest.NewRecorder()
	server.Handler().ServeHTTP(record, request)
	if record.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", record.Code)
	}
}

func TestTranscribeAudioExplainsGroqForbidden(t *testing.T) {
	store, err := cases.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	transcriber := &stubTranscriber{configured: true, err: &groq.APIError{StatusCode: http.StatusForbidden, Code: "model_access_denied"}}
	server := NewServerWithStoreAndTranscriber(agentarts.NewClient("", "", time.Second), "", store, transcriber)
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "voice.webm")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("audio data"))
	_ = writer.Close()
	request := httptest.NewRequest(http.MethodPost, "/api/transcriptions", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	record := httptest.NewRecorder()
	server.Handler().ServeHTTP(record, request)
	if record.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d", record.Code)
	}
	if !strings.Contains(record.Body.String(), "Groq 拒绝") {
		t.Fatalf("expected permission guidance, got %s", record.Body.String())
	}
}
