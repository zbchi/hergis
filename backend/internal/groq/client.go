package groq

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrNotConfigured = errors.New("Groq API key is not configured")
	ErrTimeout       = errors.New("Groq request timed out")
	ErrUpstream      = errors.New("Groq transcription failed")
)

const defaultTranscriptionURL = "https://api.groq.com/openai/v1/audio/transcriptions"

type Client struct {
	apiKey      string
	url         string
	http        *http.Client
	visionModel string
	agentModel  string
	analysisURL string
	audioModel  string
}

type APIError struct {
	StatusCode int
	Code       string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("Groq API request failed: HTTP %d (%s)", e.StatusCode, e.Code)
	}
	return fmt.Sprintf("Groq API request failed: HTTP %d", e.StatusCode)
}
func (e *APIError) Unwrap() error { return ErrUpstream }

func NewClient(apiKey, apiURL string, timeout time.Duration) *Client {
	if strings.TrimSpace(apiURL) == "" {
		apiURL = defaultTranscriptionURL
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	return &Client{apiKey: strings.TrimSpace(apiKey), url: apiURL, http: &http.Client{Timeout: timeout}, visionModel: "meta-llama/llama-4-scout-17b-16e-instruct", agentModel: "meta-llama/llama-4-scout-17b-16e-instruct", analysisURL: strings.TrimSuffix(apiURL, "/audio/transcriptions") + "/chat/completions"}
}

func (c *Client) Configured() bool { return c != nil && c.apiKey != "" }

// deepSeekASR reports whether this client targets DeepSeek's dedicated ASR
// tool endpoint, which accepts only a multipart file field and caps uploads at
// 8 MiB instead of the OpenAI-compatible Whisper shape.
func (c *Client) deepSeekASR() bool {
	if c == nil {
		return false
	}
	endpoint, err := url.Parse(c.url)
	return err == nil && strings.EqualFold(endpoint.Hostname(), "api.deepseek.com")
}

// MaxAudioBytes lets the HTTP layer enforce the provider's real upload limit.
func (c *Client) MaxAudioBytes() int {
	if c.deepSeekASR() {
		return 8 << 20
	}
	return 25 << 20
}

func (c *Client) Transcribe(ctx context.Context, filename, contentType string, audio []byte) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if !c.deepSeekASR() {
		model := c.audioModel
		if model == "" {
			model = "whisper-large-v3-turbo"
		}
		if err := writer.WriteField("model", model); err != nil {
			return "", fmt.Errorf("write Groq request: %w", err)
		}
		if err := writer.WriteField("response_format", "json"); err != nil {
			return "", fmt.Errorf("write Groq request: %w", err)
		}
	}
	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf("form-data; name=\"file\"; filename=%q", filepath.Base(filename)))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	header.Set("Content-Type", contentType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return "", fmt.Errorf("write Groq request: %w", err)
	}
	if _, err := part.Write(audio); err != nil {
		return "", fmt.Errorf("write Groq request: %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("write Groq request: %w", err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, &body)
	if err != nil {
		return "", fmt.Errorf("create Groq request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := c.http.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", ErrTimeout
		}
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		var envelope map[string]any
		_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&envelope)
		code := ""
		if details, ok := envelope["error"].(map[string]any); ok {
			code, _ = details["code"].(string)
			if code == "" {
				code, _ = details["type"].(string)
			}
		}
		return "", &APIError{StatusCode: response.StatusCode, Code: safeErrorCode(code)}
	}
	var result struct{ Text string }
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("%w: invalid response", ErrUpstream)
	}
	result.Text = strings.TrimSpace(result.Text)
	if result.Text == "" {
		return "", fmt.Errorf("%w: empty transcription", ErrUpstream)
	}
	return result.Text, nil
}

func safeErrorCode(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 64 {
		return ""
	}
	for _, r := range value {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.') {
			return ""
		}
	}
	return value
}

func (c *Client) SetVisionModel(model string) {
	if strings.TrimSpace(model) != "" {
		c.visionModel = strings.TrimSpace(model)
	}
}

// SetAudioModel permits other compatible transcription providers without
// requiring a separate client or sharing the text model's credentials.
func (c *Client) SetAudioModel(model string) {
	c.audioModel = strings.TrimSpace(model)
}

func (c *Client) SetAgentModel(model string) {
	if strings.TrimSpace(model) != "" {
		c.agentModel = strings.TrimSpace(model)
	}
}

func (c *Client) SetAnalysisURL(url string) {
	if strings.TrimSpace(url) != "" {
		c.analysisURL = strings.TrimSpace(url)
	}
}
