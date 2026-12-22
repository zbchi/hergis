package casememory

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPowerContextRoundTripAndConditionalWrite(t *testing.T) {
	var detail string
	revision := 0
	var mu sync.Mutex
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer private-test-token" {
			t.Error("server credential was not supplied")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/scopes":
			var input map[string]string
			_ = json.NewDecoder(r.Body).Decode(&input)
			if input["idempotency_key"] != "hergis.case.case-a" {
				t.Error("scope was not bound to the case")
			}
			_, _ = w.Write([]byte(`{"scope_id":"server-owned-scope"}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/topic-memory"):
			if revision == 0 {
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
			} else {
				_, _ = w.Write([]byte(`{"items":[{"scope_id":"server-owned-scope","family":"topic-memory","artifact_id":"memory-a"}],"next_cursor":null}`))
			}
		case r.Method == "GET":
			w.Header().Set("ETag", fmt.Sprintf(`"%d"`, revision))
			_ = json.NewEncoder(w).Encode(map[string]any{"scope_id": "server-owned-scope", "family": "topic-memory", "artifact_id": "memory-a", "content": map[string]string{"detail": detail}})
		default:
			if revision > 0 && r.Header.Get("If-Match") != fmt.Sprintf(`"%d"`, revision) {
				t.Error("conditional memory replacement was missing")
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			var input struct {
				Content map[string]string `json:"content"`
			}
			_ = json.NewDecoder(r.Body).Decode(&input)
			detail = input.Content["detail"]
			revision++
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer upstream.Close()
	ctx := context.Background()
	first := NewClient(upstream.URL, "private-test-token")
	_, err := first.Update(ctx, "case-a", func(state State) State {
		state.ThroughID = "first-message"
		state.Facts = []Fact{{MessageID: "first-message", Quote: "对方要求支付500元押金", At: time.Now().UTC()}}
		return state
	})
	if err != nil {
		t.Fatal(err)
	}
	// A fresh client has no process-local memory and must restore the record.
	restarted := NewClient(upstream.URL, "private-test-token")
	_, err = restarted.Update(ctx, "case-a", func(state State) State {
		if state.ThroughID != "first-message" || len(state.Facts) != 1 || state.Facts[0].Quote != "对方要求支付500元押金" {
			t.Fatal("early fact was not restored")
		}
		state.ThroughID = "later-message"
		return state
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = restarted.Update(ctx, "case-a", func(state State) State { return state })
	if err != nil || revision != 2 {
		t.Fatalf("unchanged memory was rewritten: revision=%d err=%v", revision, err)
	}
}

// Set HERGIS_TEST_MEMORY_URL to exercise a real, disposable PowerContext SQLite
// server. The same test can be run again after restarting that server.
func TestLivePowerContextSQLite(t *testing.T) {
	endpoint := os.Getenv("HERGIS_TEST_MEMORY_URL")
	if endpoint == "" {
		t.Skip("HERGIS_TEST_MEMORY_URL is not set")
	}
	caseID := "hergis-integration-memory"
	client := NewClient(endpoint, "")
	_, err := client.Update(context.Background(), caseID, func(state State) State {
		if state.ThroughID != "" && (len(state.Facts) != 1 || state.Facts[0].Quote != "第一轮的押金是500元") {
			t.Fatal("persisted early fact changed across restart")
		}
		state.ThroughID = "first-message"
		state.Facts = []Fact{{MessageID: "first-message", Quote: "第一轮的押金是500元", At: time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)}}
		return state
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := NewClient(endpoint, "").Update(context.Background(), caseID, func(state State) State { return state })
	if err != nil || len(state.Facts) != 1 || state.Facts[0].Quote != "第一轮的押金是500元" {
		t.Fatalf("live SQLite round trip failed: err=%v", err)
	}
}
