// Package knowledge indexes public Markdown documents locally. Private case
// files are never loaded here; retrieval needs no external platform or API key.
package knowledge

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

type Hit struct {
	DocumentName string   `json:"document_name"`
	Title        string   `json:"title"`
	Content      string   `json:"content"`
	SourceIDs    []string `json:"source_ids"`
}

// Index is immutable after loading, so concurrent requests can share it.
type Index struct {
	documents []Hit
}

var sourceIDPattern = regexp.MustCompile("`([a-z][a-z0-9-]+)`")

func Load(dir string) (*Index, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read public knowledge directory: %w", err)
	}
	index := &Index{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") || strings.EqualFold(name, "README.md") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 1<<20 {
			return nil, fmt.Errorf("knowledge document is unreadable or exceeds 1 MiB: %s", name)
		}
		content, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("read knowledge document %s: %w", name, err)
		}
		text := strings.TrimSpace(string(content))
		if text == "" {
			continue
		}
		title := strings.TrimSpace(strings.TrimPrefix(strings.SplitN(text, "\n", 2)[0], "#"))
		var ids []string
		for _, line := range strings.Split(text, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "来源编号：") {
				for _, match := range sourceIDPattern.FindAllStringSubmatch(line, -1) {
					ids = append(ids, match[1])
				}
				break
			}
		}
		index.documents = append(index.documents, Hit{DocumentName: name, Title: title, Content: text, SourceIDs: ids})
	}
	return index, nil
}

func (i *Index) Len() int {
	if i == nil {
		return 0
	}
	return len(i.documents)
}

// Search ranks title and body keyword matches. This is local lexical retrieval,
// not vector search. Only matching public documents are returned, in stable order.
func (i *Index) Search(query string, limit int) []Hit {
	if i == nil || limit <= 0 {
		return nil
	}
	terms := queryTerms(query)
	type match struct {
		hit   Hit
		score int
	}
	var matches []match
	for _, doc := range i.documents {
		title, body := strings.ToLower(doc.Title), strings.ToLower(doc.Content)
		score := 0
		for term := range terms {
			if strings.Contains(title, term) {
				score += 6
			}
			if strings.Contains(body, term) {
				score++
			}
		}
		if score >= 3 {
			matches = append(matches, match{hit: doc, score: score})
		}
	}
	sort.SliceStable(matches, func(a, b int) bool { return matches[a].score > matches[b].score })
	if len(matches) > limit {
		matches = matches[:limit]
	}
	results := make([]Hit, 0, len(matches))
	for _, item := range matches {
		results = append(results, item.hit)
	}
	return results
}

func queryTerms(query string) map[string]bool {
	terms := make(map[string]bool)
	for _, word := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		runes := []rune(word)
		if len(runes) >= 2 {
			terms[word] = true
		}
		for n := 0; n+1 < len(runes); n++ {
			if unicode.Is(unicode.Han, runes[n]) && unicode.Is(unicode.Han, runes[n+1]) {
				terms[string(runes[n:n+2])] = true
			}
		}
	}
	return terms
}
