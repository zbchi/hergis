package knowledge

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectKnowledgeRetrieval(t *testing.T) {
	index, err := Load("../../../knowledge_base/agentarts")
	if err != nil {
		t.Fatal(err)
	}
	if index.Len() != 7 {
		t.Fatalf("expected seven public documents, got %d", index.Len())
	}
	for _, tc := range []struct{ query, filename string }{
		{"刷单返利是什么", "01-刷单返利.md"},
		{"冒充电商客服退款", "02-冒充电商客服.md"},
		{"屏幕共享有什么风险", "05-屏幕共享与紧急处置.md"},
		{"反电信网络诈骗法法律背景", "07-法律背景.md"},
	} {
		hits := index.Search(tc.query, 1)
		if len(hits) != 1 || hits[0].DocumentName != tc.filename || len(hits[0].SourceIDs) == 0 {
			t.Errorf("query %q: unexpected hits %#v", tc.query, hits)
		}
	}
	if hits := index.Search("番茄炒鸡蛋的做法", 3); len(hits) != 0 {
		t.Fatalf("unrelated cooking question matched fraud knowledge: %#v", hits)
	}
}

func TestKnowledgeLoadSkipsReadmeAndEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{"README.md": "do not retrieve", "empty.md": " ", "facts.json": "not a document"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	index, err := Load(dir)
	if err != nil || index.Len() != 0 {
		t.Fatalf("unexpected empty index: %#v %v", index, err)
	}
}
