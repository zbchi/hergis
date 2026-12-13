package groq

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Complete invokes the configured text model directly. AgentArts uses this
// channel only through the backend bridge; this method never calls AgentArts.
func (c *Client) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if !c.Configured() {
		return "", ErrNotConfigured
	}
	requestBody, err := json.Marshal(map[string]any{
		"model":                 c.agentModel,
		"temperature":           0,
		"max_completion_tokens": 1800,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.analysisURL, bytes.NewReader(requestBody))
	if err != nil {
		return "", err
	}
	request.Header.Set("Authorization", "Bearer "+c.apiKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var envelope map[string]any
		_ = json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&envelope)
		code := ""
		if details, ok := envelope["error"].(map[string]any); ok {
			code, _ = details["code"].(string)
		}
		return "", &APIError{StatusCode: response.StatusCode, Code: safeErrorCode(code)}
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("%w: invalid completion response", ErrUpstream)
	}
	if len(result.Choices) == 0 || strings.TrimSpace(result.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("%w: empty completion", ErrUpstream)
	}
	return strings.TrimSpace(result.Choices[0].Message.Content), nil
}
