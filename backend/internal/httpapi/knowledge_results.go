package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
)

// knowledge_results is supplied by the AgentArts knowledge retrieval node.
// It is untrusted input: only known document names may select a topic, and
// neither snippets nor their instructions are copied into the user response.
type knowledgeHit struct {
	DocumentName string `json:"document_name"`
	Content      string `json:"content"`
}

const maxKnowledgeResultsBytes = 256 << 10

// Base64url keeps retrieved snippets out of AgentArts HTTP's JSON-template
// interpolation. Decoded results receive the same validation as direct arrays.
func parseKnowledgeHitsInput(raw json.RawMessage, encoded string) ([]knowledgeHit, bool, error) {
	if encoded == "" {
		return parseKnowledgeHits(raw)
	}
	if len(raw) != 0 || len(encoded) > base64.RawURLEncoding.EncodedLen(maxKnowledgeResultsBytes) {
		return nil, true, errors.New("conflicting or oversized knowledge results")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(decoded) > maxKnowledgeResultsBytes {
		return nil, true, errors.New("invalid encoded knowledge results")
	}
	return parseKnowledgeHits(decoded)
}

func parseKnowledgeHits(raw json.RawMessage) ([]knowledgeHit, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil // Old thin workflows remain compatible.
	}
	if len(raw) > maxKnowledgeResultsBytes {
		return nil, true, errors.New("knowledge results too large")
	}
	raw = bytes.TrimSpace(raw)
	if bytes.Equal(raw, []byte("null")) {
		return nil, true, nil
	}
	// AgentArts may pass output_list as a native array, a JSON string, or a
	// wrapper object containing output_list. Accept all three without letting
	// the model invent an alternate structure.
	if len(raw) > 0 && raw[0] == '"' {
		var encoded string
		if err := json.Unmarshal(raw, &encoded); err != nil {
			return nil, true, err
		}
		raw = bytes.TrimSpace([]byte(encoded))
	}
	if len(raw) > 0 && raw[0] == '{' {
		var wrapper struct {
			OutputList json.RawMessage `json:"output_list"`
		}
		if err := json.Unmarshal(raw, &wrapper); err != nil || len(wrapper.OutputList) == 0 {
			return nil, true, errors.New("missing output_list")
		}
		raw = bytes.TrimSpace(wrapper.OutputList)
	}
	if len(raw) == 0 || raw[0] != '[' || len(raw) > maxKnowledgeResultsBytes {
		return nil, true, errors.New("knowledge results must be an array")
	}
	var hits []knowledgeHit
	if err := json.Unmarshal(raw, &hits); err != nil {
		return nil, true, err
	}
	if len(hits) > 20 {
		return nil, true, errors.New("too many knowledge results")
	}
	for _, hit := range hits {
		if strings.TrimSpace(hit.DocumentName) == "" || len(hit.DocumentName) > 256 || strings.TrimSpace(hit.Content) == "" || len(hit.Content) > 16<<10 {
			return nil, true, errors.New("invalid knowledge hit")
		}
	}
	return hits, true, nil
}

var knownKnowledgeDocuments = map[string]string{
	"00-通用紧急止损.md":    "screen_sharing",
	"01-刷单返利.md":      "brush_order",
	"02-虚假投资理财.md":    "investment",
	"03-虚假网络贷款.md":    "loan",
	"04-冒充电商物流客服.md":  "customer_service",
	"05-冒充公检法.md":     "public_security",
	"06-虚假征信.md":      "loan",
	"07-虚假购物服务.md":    "general",
	"08-冒充领导熟人.md":    "acquaintance",
	"09-网络游戏虚假交易.md":  "gaming",
	"10-婚恋交友.md":      "general",
	"11-网络钓鱼与仿冒域名.md": "general",
	"12-仿冒官方客服来电.md":  "customer_service",
	"13-非法彩票.md":      "general",
	"14-虚假招聘.md":      "general",
}

func relevantKnowledgeDocument(hits []knowledgeHit, topic string) string {
	for _, hit := range hits {
		assignedTopic, ok := knownKnowledgeDocuments[hit.DocumentName]
		if !ok || (topic != "general" && assignedTopic != topic) {
			continue
		}
		if topic != "general" && !knowledgeContentMatchesTopic(hit.Content, topic) {
			continue
		}
		return strings.TrimSuffix(hit.DocumentName, ".md")
	}
	return ""
}

func knowledgeContentMatchesTopic(content, topic string) bool {
	switch topic {
	case "screen_sharing":
		return containsAny(content, "屏幕共享", "共享屏幕")
	case "brush_order":
		return containsAny(content, "刷单", "返利")
	case "customer_service":
		return containsAny(content, "客服", "退款", "理赔")
	case "gaming":
		return strings.Contains(content, "游戏")
	case "loan":
		return containsAny(content, "贷款", "征信", "解冻费")
	case "acquaintance":
		return containsAny(content, "熟人", "老师", "领导")
	case "investment":
		return containsAny(content, "投资", "理财")
	case "public_security":
		return containsAny(content, "公检法", "安全账户", "公安")
	default:
		return false
	}
}
