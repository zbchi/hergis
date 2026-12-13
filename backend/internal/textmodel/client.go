package textmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrNotConfigured = errors.New("backend text model is not configured")

// APIError contains only the status code, never an upstream body or API key.
type APIError struct{ StatusCode int }

func (e *APIError) Error() string { return fmt.Sprintf("text model returned HTTP %d", e.StatusCode) }

// Client calls an OpenAI-compatible chat-completions endpoint directly.
type Client struct {
	url   string
	key   string
	model string
	http  *http.Client
}

func NewClient(apiURL, apiKey, model string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 35 * time.Second
	}
	return &Client{
		url:   strings.TrimSpace(apiURL),
		key:   strings.TrimSpace(apiKey),
		model: strings.TrimSpace(model),
		http:  &http.Client{Timeout: timeout},
	}
}

func (c *Client) Configured() bool {
	return c != nil && c.url != "" && c.key != "" && c.model != ""
}

func (c *Client) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	return c.complete(ctx, systemPrompt, userPrompt, true)
}

func (c *Client) complete(ctx context.Context, systemPrompt string, content any, structured bool) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	payload := map[string]any{
		"model":       c.model,
		"temperature": 0,
		"max_tokens":  1800,
		"messages": []map[string]any{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": content},
		},
	}
	if structured {
		payload["response_format"] = map[string]string{"type": "json_object"}
	}
	// DeepSeek's thinking mode is disabled for bounded, structured tasks. Other
	// providers receive only the compatible request fields.
	if endpoint, err := url.Parse(c.url); err == nil && endpoint.Hostname() == "api.deepseek.com" {
		payload["thinking"] = map[string]string{"type": "disabled"}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("create text model request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("call text model: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &APIError{StatusCode: resp.StatusCode}
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("decode text model response: %w", err)
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", errors.New("text model returned an empty answer")
	}
	return strings.TrimSpace(result.Choices[0].Message.Content), nil
}
