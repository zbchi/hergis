package agentarts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"
)

func TestNewClientIgnoresProcessProxyByDefault(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7897")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7897")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:7897")

	client := NewClient("https://agentarts.example/invocations", "test-key", time.Second)
	transport, ok := client.httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatal("expected HTTP transport")
	}
	if transport.Proxy != nil {
		t.Fatal("default AgentArts client must not inherit process proxy settings")
	}
}

func TestInvokeSendsPublishedRuntimeRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("unexpected Authorization header: %q", got)
		}
		if got := r.Header.Get("X-Invoke-Mode"); got != "published" {
			t.Errorf("unexpected invoke mode: %q", got)
		}
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Errorf("unexpected Accept header: %q", got)
		}
		if got := r.Header.Get("x-hw-agentarts-session-id"); got != "session-001" {
			t.Errorf("unexpected session ID: %q", got)
		}

		var request invokeRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if request.Query != "hello" {
			t.Errorf("unexpected query: %q", request.Query)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"event":"message","data":{"text":"risk result"}}`))
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", time.Second)
	result, err := client.Invoke(context.Background(), "session-001", "hello")
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if result.Text != "risk result" {
		t.Fatalf("unexpected result text: %q", result.Text)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code: %d", result.StatusCode)
	}
}

func TestInvokeRejectsNonOKStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created but not OK"))
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", time.Second)
	_, err := client.Invoke(context.Background(), "session-001", "hello")
	if err == nil {
		t.Fatal("expected non-200 AgentArts status to fail")
	}
	if !strings.Contains(err.Error(), "HTTP 201") {
		t.Fatalf("unexpected error: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestInvokeClassifiesConnectionEOF(t *testing.T) {
	client := NewClient("https://agentarts.example/invocations", "test-key", time.Second)
	client.httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.EOF
	})

	_, err := client.Invoke(context.Background(), "session-001", "hello")
	if !errors.Is(err, ErrConnectionClosed) {
		t.Fatalf("expected connection-closed error, got %v", err)
	}
}

func TestInvokeRetriesEOFBeforeRequestWasWritten(t *testing.T) {
	attempts := 0
	client := NewClient("https://agentarts.example/invocations", "test-key", time.Second)
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Errorf("read attempt %d body: %v", attempts, err)
		}
		if string(body) != `{"query":"hello"}` {
			t.Errorf("attempt %d got unexpected body %q", attempts, body)
		}
		if attempts == 1 {
			return nil, io.EOF
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"event":"message","data":{"text":"ok"}}`)),
			Request:    request,
		}, nil
	})

	result, err := client.Invoke(context.Background(), "session-001", "hello")
	if err != nil {
		t.Fatalf("Invoke returned error after safe retry: %v", err)
	}
	if attempts != 2 || result.Text != "ok" {
		t.Fatalf("expected successful second attempt, got attempts=%d result=%#v", attempts, result)
	}
}

func TestInvokeDoesNotRetryEOFAfterRequestWasWritten(t *testing.T) {
	attempts := 0
	client := NewClient("https://agentarts.example/invocations", "test-key", time.Second)
	client.httpClient.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		attempts++
		trace := httptrace.ContextClientTrace(request.Context())
		trace.WroteRequest(httptrace.WroteRequestInfo{})
		return nil, io.EOF
	})

	_, err := client.Invoke(context.Background(), "session-001", "hello")
	if !errors.Is(err, ErrConnectionClosed) {
		t.Fatalf("expected connection-closed error, got %v", err)
	}
	if attempts != 1 {
		t.Fatalf("request may have reached AgentArts; expected no retry, got %d attempts", attempts)
	}
}

func TestInvokePrefersSummaryResponseOverMessageContentChunks(t *testing.T) {
	const summary = `{"reply":"存在刷单风险","risk_level":"high","risk_signals":["要求充值"]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"event\":\"message\",\"content\":\"{\\\"reply\\\":\"重复的分片\"}\"}\n\n" +
				"data: {\"event\":\"summary_response\",\"content\":" + mustJSON(summary) + "}\n\n",
		))
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", time.Second)
	result, err := client.Invoke(context.Background(), "session-001", "hello")
	if err != nil {
		t.Fatalf("Invoke returned error: %v", err)
	}
	if result.Text != summary {
		t.Fatalf("expected complete summary response, got %q", result.Text)
	}
}

func TestExtractTextPrefersFinishedMessageSummaryOverInputEcho(t *testing.T) {
	const summary = `{"reply":"请先不要支付","risk_level":"high"}`
	stream := "data: {\"event\":\"message\",\"data\":{\"text\":\"{\\\"reply\\\":\"}}\n\n" +
		"data: {\"event\":\"message\",\"data\":{\"text\":\" 请先不要支付\"}}\n\n" +
		"data: {\"event\":\"message\",\"data\":{\"text\":\"\",\"summary\":" + mustJSON(summary) + ",\"is_finished\":true}}\n\n" +
		"data: {\"event\":\"task_terminated\",\"data\":{\"query\":\"private-case-handle\"}}\n\n"
	if got := extractText([]byte(stream)); got != summary {
		t.Fatalf("expected finished summary only, got %q", got)
	}
}

func mustJSON(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}
