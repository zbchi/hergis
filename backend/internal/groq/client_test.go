package groq

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTranscribeBuildsGroqMultipartRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected authorization header")
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			return
		}
		if r.FormValue("model") != "whisper-large-v3-turbo" {
			t.Errorf("unexpected model: %q", r.FormValue("model"))
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("read audio: %v", err)
			return
		}
		defer file.Close()
		if header.Filename != "sample.webm" {
			t.Errorf("unexpected filename: %q", header.Filename)
		}
		data, _ := io.ReadAll(file)
		if string(data) != "audio bytes" {
			t.Errorf("unexpected audio: %q", data)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{\"text\":\"  转写结果  \"}")
	}))
	defer server.Close()
	client := NewClient("test-key", server.URL, time.Second)
	text, err := client.Transcribe(context.Background(), "sample.webm", "audio/webm", []byte("audio bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if text != "转写结果" {
		t.Fatalf("unexpected transcription: %q", text)
	}
}

func TestDeepSeekASRSendsOnlyFileField(t *testing.T) {
	client := NewClient("test-key", "https://api.deepseek.com/v1/tools/asr", time.Second)
	client.http = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.deepseek.com" {
			t.Errorf("unexpected host: %q", r.URL.Host)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			return nil, err
		}
		if _, ok := r.MultipartForm.Value["model"]; ok {
			t.Errorf("DeepSeek ASR must not receive a model field")
		}
		if _, ok := r.MultipartForm.Value["response_format"]; ok {
			t.Errorf("DeepSeek ASR must not receive response_format")
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("read audio: %v", err)
			return nil, err
		}
		defer file.Close()
		if header.Filename != "audio-1.wav" {
			t.Errorf("unexpected filename: %q", header.Filename)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"request_id":"test","text":"识别结果","duration_ms":1200}`)),
		}, nil
	})}
	text, err := client.Transcribe(context.Background(), "audio-1.wav", "audio/wav", []byte("wav bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if text != "识别结果" {
		t.Fatalf("unexpected transcription: %q", text)
	}
	if client.MaxAudioBytes() != 8<<20 {
		t.Fatalf("unexpected DeepSeek audio limit: %d", client.MaxAudioBytes())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTranscribeRequiresKey(t *testing.T) {
	client := NewClient("", "", time.Second)
	if _, err := client.Transcribe(context.Background(), "sample.webm", "audio/webm", []byte("audio")); err != ErrNotConfigured {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestTranscribeReturnsForbiddenStatusAndCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"code":"model_access_denied","message":"details"}}`)
	}))
	defer server.Close()
	client := NewClient("test-key", server.URL, time.Second)
	_, err := client.Transcribe(context.Background(), "sample.webm", "audio/webm", []byte("audio"))
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !errors.Is(err, ErrUpstream) {
		t.Fatalf("expected wrapped APIError, got %v", err)
	}
	if apiErr.StatusCode != http.StatusForbidden || apiErr.Code != "model_access_denied" {
		t.Fatalf("unexpected upstream error: %#v", apiErr)
	}
}
