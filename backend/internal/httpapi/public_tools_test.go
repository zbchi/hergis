package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"shieldagent/backend/internal/agentarts"
)

func TestOfficialSourceLookupUsesCatalogOnly(t *testing.T) {
	server := NewServer(agentarts.NewClient("", "", time.Second), "")
	if err := server.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	known := callCaseTool(handler, "/api/tools/official-source/lookup", `{"source_id":"nfra-new-fraud-2024"}`, testToolKey)
	if known.Code != http.StatusOK || !strings.Contains(known.Body.String(), "app.www.gov.cn") {
		t.Fatalf("known official source missing: %d %s", known.Code, known.Body.String())
	}
	missing := callCaseTool(handler, "/api/tools/official-source/lookup", `{"source_id":"fabricated-id"}`, testToolKey)
	var body struct {
		Items []officialSource `json:"items"`
	}
	if err := json.Unmarshal(missing.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if missing.Code != http.StatusOK || len(body.Items) != 0 {
		t.Fatalf("fabricated source returned as real: %d %s", missing.Code, missing.Body.String())
	}
}

func TestOfficialSourceCatalogHasTraceableHTTPSDocuments(t *testing.T) {
	var catalog []officialSource
	if err := json.Unmarshal(officialSourceJSON, &catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog) < 5 {
		t.Fatalf("catalog unexpectedly small: %d", len(catalog))
	}
	seen := make(map[string]bool)
	for _, item := range catalog {
		parsed, err := url.Parse(item.URL)
		if item.SourceID == "" || seen[item.SourceID] || item.Title == "" || item.Publisher == "" || len(item.Topics) == 0 || err != nil || parsed.Scheme != "https" || !strings.HasSuffix(parsed.Hostname(), ".gov.cn") {
			t.Fatalf("invalid or duplicate official source: %#v", item)
		}
		if _, err := time.Parse("2006-01-02", item.PublishedAt); err != nil {
			t.Fatalf("invalid source publication date for %s: %v", item.SourceID, err)
		}
		seen[item.SourceID] = true
	}
}

func TestURLStructureToolDoesNotClaimSafety(t *testing.T) {
	server := NewServer(agentarts.NewClient("", "", time.Second), "")
	if err := server.ConfigureCaseTools(testToolKey, testHandleSecret); err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	result := callCaseTool(handler, "/api/tools/url-structure/check", `{"url":"http://user@192.0.2.1:8080/pay"}`, testToolKey)
	if result.Code != http.StatusOK {
		t.Fatalf("URL check failed: %d %s", result.Code, result.Body.String())
	}
	var body struct {
		ValidURL bool     `json:"valid_url"`
		Host     string   `json:"host"`
		Signals  []string `json:"signals"`
		Note     string   `json:"note"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.ValidURL || body.Host != "192.0.2.1" || len(body.Signals) < 2 || !strings.Contains(body.Note, "不代表网址安全") {
		t.Fatalf("URL tool overstated or missed structural signal: %#v", body)
	}
	unauthorized := callCaseTool(handler, "/api/tools/url-structure/check", `{"url":"https://example.com"}`, "")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("URL tool accepted unauthenticated call: %d", unauthorized.Code)
	}
}
