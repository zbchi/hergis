package agentarts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

var (
	ErrNotConfigured    = errors.New("AgentArts API is not configured")
	ErrTimeout          = errors.New("AgentArts request timed out")
	ErrConnectionClosed = errors.New("AgentArts connection closed unexpectedly")
)

// Client is the only backend component that knows the AgentArts API format.
// Keeping this boundary small makes it possible to replace or extend the
// platform integration without spreading platform-specific details through
// HTTP handlers and future business services.
type Client struct {
	apiURL     string
	apiKey     string
	httpClient *http.Client
}

type invokeRequest struct {
	Query string `json:"query"`
}

type InvokeResult struct {
	Text       string
	Raw        string
	StatusCode int
}

func NewClient(apiURL, apiKey string, timeout time.Duration) *Client {
	return NewClientWithProxy(apiURL, apiKey, timeout, "")
}

func NewClientWithProxy(apiURL, apiKey string, timeout time.Duration, proxyURL string) *Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Do not inherit HTTP(S)_PROXY/ALL_PROXY from the shell. AgentArts calls
	// are routed directly unless a proxy is explicitly configured for them.
	transport.Proxy = nil
	if parsed, err := url.Parse(strings.TrimSpace(proxyURL)); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		transport.Proxy = http.ProxyURL(parsed)
	}

	return &Client{
		apiURL: strings.TrimSpace(apiURL),
		apiKey: strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
		},
	}
}

func (c *Client) Configured() bool {
	return c.apiURL != "" && c.apiKey != ""
}

func (c *Client) Invoke(ctx context.Context, sessionID, query string) (InvokeResult, error) {
	if !c.Configured() {
		return InvokeResult{}, ErrNotConfigured
	}

	body, err := json.Marshal(invokeRequest{
		Query: query,
	})
	if err != nil {
		return InvokeResult{}, fmt.Errorf("marshal AgentArts request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.apiURL, bytes.NewReader(body))
	if err != nil {
		return InvokeResult{}, fmt.Errorf("create AgentArts request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("X-Invoke-Mode", "published")
	req.Header.Set("x-hw-agentarts-session-id", sessionID)

	resp, err := c.doRequest(req)
	if err != nil {
		if isTimeout(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return InvokeResult{}, fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		if isConnectionClosed(err) {
			return InvokeResult{}, fmt.Errorf("%w: %v", ErrConnectionClosed, err)
		}
		return InvokeResult{}, fmt.Errorf("call AgentArts: %w", err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		if isTimeout(err) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return InvokeResult{}, fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		if isConnectionClosed(err) {
			return InvokeResult{}, fmt.Errorf("%w: %v", ErrConnectionClosed, err)
		}
		return InvokeResult{}, fmt.Errorf("read AgentArts response: %w", err)
	}

	result := InvokeResult{
		Text:       extractText(responseBody),
		Raw:        string(responseBody),
		StatusCode: resp.StatusCode,
	}
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("AgentArts returned HTTP %d: %s", resp.StatusCode, truncate(result.Raw, 500))
	}

	return result, nil
}

func (c *Client) doRequest(req *http.Request) (*http.Response, error) {
	for attempt := 0; attempt < 2; attempt++ {
		attemptReq := req.Clone(req.Context())
		if attempt > 0 {
			if req.GetBody == nil {
				return nil, fmt.Errorf("retry AgentArts request body is not replayable")
			}
			body, err := req.GetBody()
			if err != nil {
				return nil, fmt.Errorf("recreate AgentArts request body: %w", err)
			}
			attemptReq.Body = body
		}

		var wroteRequest atomic.Bool
		trace := &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) {
				wroteRequest.Store(true)
			},
		}
		attemptReq = attemptReq.WithContext(httptrace.WithClientTrace(attemptReq.Context(), trace))
		response, err := c.httpClient.Do(attemptReq)
		if err == nil || attempt != 0 || !isConnectionClosed(err) || wroteRequest.Load() {
			return response, err
		}
	}
	return nil, errors.New("AgentArts request failed")
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var networkError net.Error
	return errors.As(err, &networkError) && networkError.Timeout()
}

func isConnectionClosed(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func extractText(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return ""
	}

	// A published runtime may return one JSON object or a stream of JSON/SSE
	// events. Support both forms so the backend remains useful while the exact
	// response shape is being verified against the team's AgentArts instance.
	var messageParts []string
	var genericParts []string
	var summaryText string
	var finalMessageSummary string
	sawEvent := false
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "data:")
		line = strings.TrimSpace(line)
		if line == "" || line == "[DONE]" {
			continue
		}

		var value any
		if err := json.Unmarshal([]byte(line), &value); err != nil {
			continue
		}
		if event, ok := value.(map[string]any); ok {
			eventName, _ := event["event"].(string)
			if eventName != "" {
				sawEvent = true
			}
			switch eventName {
			case "summary_response":
				if text := findText(event); text != "" {
					summaryText = text
				}
				continue
			case "message":
				if data, ok := event["data"].(map[string]any); ok {
					if finished, _ := data["is_finished"].(bool); finished {
						if summary, _ := data["summary"].(string); strings.TrimSpace(summary) != "" {
							finalMessageSummary = summary
						}
					}
				}
				if text := findText(event); text != "" {
					messageParts = append(messageParts, text)
				}
				continue
			}
		}
		if text := findText(value); text != "" {
			genericParts = append(genericParts, text)
		}
	}

	// AgentArts emits token-level message.content events and then a complete
	// summary_response. Prefer the complete response so the same JSON is not
	// concatenated twice.
	if summaryText != "" {
		return summaryText
	}
	if finalMessageSummary != "" {
		return finalMessageSummary
	}
	if len(messageParts) > 0 {
		return strings.Join(messageParts, "")
	}
	if len(genericParts) > 0 {
		return strings.Join(genericParts, "")
	}
	if sawEvent {
		return ""
	}

	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err == nil {
		if text := findText(value); text != "" {
			return text
		}
	}

	return trimmed
}

func findText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case map[string]any:
		for _, key := range []string{"text", "content", "summary", "reply", "answer", "output"} {
			if candidate, ok := typed[key]; ok {
				if text := findText(candidate); text != "" {
					return text
				}
			}
		}
		for _, key := range []string{"data", "message", "result"} {
			if candidate, ok := typed[key]; ok {
				if text := findText(candidate); text != "" {
					return text
				}
			}
		}
	case []any:
		var parts []string
		for _, item := range typed {
			if text := findText(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "")
	}
	return ""
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max] + "..."
}
