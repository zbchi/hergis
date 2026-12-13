package httpapi

import (
	_ "embed"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
)

//go:embed official_sources.json
var officialSourceJSON []byte

type officialSource struct {
	SourceID    string   `json:"source_id"`
	Title       string   `json:"title"`
	Publisher   string   `json:"publisher"`
	PublishedAt string   `json:"published_at"`
	URL         string   `json:"url"`
	Topics      []string `json:"topics"`
}

type sourceLookupRequest struct {
	SourceID string `json:"source_id,omitempty"`
	Topic    string `json:"topic,omitempty"`
}

type urlCheckRequest struct {
	URL string `json:"url"`
}

func (s *Server) toolLookupOfficialSource(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	var input sourceLookupRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "来源查询格式错误")
		return
	}
	if input.SourceID == "" && input.Topic == "" {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "请提供来源编号或主题")
		return
	}
	var catalog []officialSource
	if err := json.Unmarshal(officialSourceJSON, &catalog); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "可信来源目录不可用")
		return
	}
	results := make([]officialSource, 0)
	for _, source := range catalog {
		if input.SourceID != "" && source.SourceID != input.SourceID {
			continue
		}
		if input.Topic != "" {
			found := false
			for _, topic := range source.Topics {
				if topic == input.Topic {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		results = append(results, source)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": results})
}

func (s *Server) toolCheckURLStructure(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeTool(w, r) {
		return
	}
	var input urlCheckRequest
	if err := decodeJSON(w, r, &input); err != nil || len(input.URL) > 4096 {
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "网址格式错误或过长")
		return
	}
	parsed, err := url.Parse(strings.TrimSpace(input.URL))
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		writeJSON(w, http.StatusOK, map[string]any{
			"valid_url": false, "signals": []string{"不是完整的 HTTP(S) 网址"},
			"note": "仅检查网址结构，不查询站点内容、注册主体或黑名单，不能判断安全性。",
		})
		return
	}
	host := strings.ToLower(parsed.Hostname())
	signals := make([]string, 0)
	if parsed.Scheme != "https" {
		signals = append(signals, "该网址未使用 HTTPS")
	}
	if parsed.User != nil {
		signals = append(signals, "网址包含用户信息，容易造成域名视觉混淆")
	}
	if net.ParseIP(host) != nil {
		signals = append(signals, "网址使用 IP 地址而非普通域名")
	}
	if strings.Contains(host, "xn--") {
		signals = append(signals, "域名包含国际化编码，应核对实际显示字符")
	}
	if port := parsed.Port(); port != "" && port != "80" && port != "443" {
		signals = append(signals, "网址使用非标准端口")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid_url": true, "host": host, "scheme": parsed.Scheme, "signals": signals,
		"note": "仅检查网址结构，不查询站点内容、注册主体或黑名单；没有发现结构信号也不代表网址安全。",
	})
}
