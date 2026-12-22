// Package casememory persists case-scoped, extractive memory in PowerContext.
// Original messages remain authoritative in the case store; this is a rebuildable
// projection, stored in the PowerContext server's local SQLite database.
package casememory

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
	"sync"
	"time"
)

const Schema = "hergis.case-memory.v1"

type Fact struct {
	MessageID string    `json:"message_id"`
	Quote     string    `json:"quote"`
	Question  string    `json:"question,omitempty"`
	At        time.Time `json:"recorded_at"`
}

type State struct {
	Schema    string `json:"schema"`
	CaseID    string `json:"case_id"`
	ThroughID string `json:"through_message_id"`
	Facts     []Fact `json:"facts"`
}

// Client owns no case authorization: callers must pass a case ID already
// authorized by the backend. Scope IDs are allocated by PowerContext and are
// never accepted from browser input or model output.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
	locks   [64]sync.Mutex
}

func NewClient(baseURL, token string) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), token: token, http: &http.Client{Timeout: 3 * time.Second}}
}

func (c *Client) Enabled() bool { return c != nil && c.baseURL != "" }

type artifact struct {
	ID      string `json:"artifact_id"`
	ScopeID string `json:"scope_id"`
	Family  string `json:"family"`
	Content struct {
		Detail string `json:"detail"`
	} `json:"content"`
}

// Update serializes read/modify/write per case within this single backend.
// PowerContext ETags additionally prevent silent overwrites by another writer.
// A failure returns no derived state: callers can rebuild from original messages.
func (c *Client) Update(ctx context.Context, caseID string, change func(State) State) (State, error) {
	if !c.Enabled() || caseID == "" {
		return State{}, errors.New("case memory is not configured")
	}
	var bucket uint32
	for _, char := range caseID {
		bucket = bucket*31 + uint32(char)
	}
	lock := &c.locks[bucket%uint32(len(c.locks))]
	lock.Lock()
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var scope struct {
		ID string `json:"scope_id"`
	}
	_, err := c.request(ctx, http.MethodPost, "/v1/scopes", map[string]string{
		"title": "Hergis case " + caseID, "summary": "Private case memory; user statements only.",
		"idempotency_key": "hergis.case." + caseID,
	}, "", &scope)
	if err != nil {
		return State{}, err
	}
	if scope.ID == "" {
		return State{}, errors.New("PowerContext returned an empty scope")
	}
	root := "/v1/scopes/" + url.PathEscape(scope.ID) + "/artifacts"
	var page struct {
		Items []artifact `json:"items"`
	}
	if _, err := c.request(ctx, http.MethodGet, root+"/topic-memory?limit=2", nil, "", &page); err != nil {
		return State{}, err
	}
	if len(page.Items) > 1 {
		return State{}, errors.New("case memory scope contains multiple summaries")
	}
	state := State{Schema: Schema, CaseID: caseID}
	var etag, path string
	if len(page.Items) == 1 {
		item := page.Items[0]
		if item.ScopeID != scope.ID || item.Family != "topic-memory" || item.ID == "" {
			return State{}, errors.New("case memory scope mismatch")
		}
		path = root + "/topic-memory/" + url.PathEscape(item.ID)
		etag, err = c.request(ctx, http.MethodGet, path, nil, "", &item)
		if err != nil {
			return State{}, err
		}
		if item.ScopeID != scope.ID || item.Family != "topic-memory" || etag == "" {
			return State{}, errors.New("case memory response mismatch")
		}
		if err := json.Unmarshal([]byte(item.Content.Detail), &state); err != nil || state.Schema != Schema || state.CaseID != caseID {
			return State{}, errors.New("unsupported case memory document")
		}
	}
	previous, _ := json.Marshal(state)
	state = change(state)
	detail, err := json.Marshal(state)
	if err != nil {
		return State{}, err
	}
	if bytes.Equal(previous, detail) {
		return state, nil
	}
	content := map[string]string{
		"title": "本案用户陈述记忆", "summary": "按原消息和记录时间保存的用户陈述；以最新更正为准。", "detail": string(detail),
	}
	payload := map[string]any{"content": content}
	method := http.MethodPut
	if path == "" {
		method, path = http.MethodPost, root
		payload["family"] = "topic-memory"
	}
	if _, err := c.request(ctx, method, path, payload, etag, nil); err != nil {
		return State{}, err
	}
	return state, nil
}

func (c *Client) request(ctx context.Context, method, path string, payload any, etag string, out any) (string, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return "", errors.New("invalid PowerContext URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if etag != "" {
		req.Header.Set("If-Match", etag)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("PowerContext request unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Upstream bodies can contain private memory. Keep them out of logs.
		return "", fmt.Errorf("PowerContext HTTP %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out); err != nil {
			return "", errors.New("invalid PowerContext response")
		}
	}
	return resp.Header.Get("ETag"), nil
}
