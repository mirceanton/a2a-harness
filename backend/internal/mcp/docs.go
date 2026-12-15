package mcp

import (
	"context"
	"embed"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed kb/*.md
var kbFS embed.FS

// kbSection is one searchable chunk: a file's intro or one of its ## sections.
type kbSection struct {
	source string // file name, e.g. automations.md
	title  string // article title, plus the section heading when there is one
	text   string
}

var (
	kbOnce     sync.Once
	kbSections []kbSection
)

// sections parses the embedded knowledge base once. The intro before the first ## is one section; each ##
// heading starts another. Articles are small, so whole sections are returned rather than fragments.
func sections() []kbSection {
	kbOnce.Do(func() {
		entries, err := kbFS.ReadDir("kb")
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			raw, err := kbFS.ReadFile("kb/" + e.Name())
			if err != nil {
				continue
			}
			kbSections = append(kbSections, splitArticle(e.Name(), string(raw))...)
		}
		sort.Slice(kbSections, func(i, j int) bool {
			if kbSections[i].source != kbSections[j].source {
				return kbSections[i].source < kbSections[j].source
			}
			return kbSections[i].title < kbSections[j].title
		})
	})
	return kbSections
}

func splitArticle(source, text string) []kbSection {
	lines := strings.Split(text, "\n")
	article := strings.TrimSuffix(source, ".md")
	var out []kbSection
	title, start := article, 0
	var body []string
	flush := func() {
		content := strings.TrimSpace(strings.Join(body, "\n"))
		if content == "" {
			return
		}
		out = append(out, kbSection{source: source, title: title, text: content})
		body = nil
	}
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "# "):
			article = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			title = article
			start = i + 1
		case strings.HasPrefix(line, "## "):
			flush()
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			title = article + " · " + heading
			start = i + 1
		default:
			if i >= start {
				body = append(body, line)
			}
		}
	}
	flush()
	return out
}

// searchDocs scores sections by the query's words: a section must match at least one word; matching more
// distinct words ranks higher, occurrences and title matches add weight. Deterministic and dependency-free.
func searchDocs(query string, max int) []kbSection {
	words := queryWords(query)
	if len(words) == 0 {
		return nil
	}
	type scored struct {
		section kbSection
		score   int
	}
	var hits []scored
	for _, s := range sections() {
		title := strings.ToLower(s.title)
		text := strings.ToLower(s.text)
		distinct, total := 0, 0
		for _, w := range words {
			n := strings.Count(text, w) + strings.Count(title, w)*3
			if n > 0 {
				distinct++
				total += n
			}
		}
		if distinct == 0 {
			continue
		}
		hits = append(hits, scored{section: s, score: distinct*100 + total})
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	if len(hits) == 0 {
		return nil
	}
	if max > 0 && len(hits) > max {
		hits = hits[:max]
	}
	out := make([]kbSection, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.section)
	}
	return out
}

// queryWords lower-cases and splits on non-letters/digits, dropping one-character fragments.
func queryWords(query string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len(w) > 1 {
			out = append(out, w)
		}
	}
	return out
}

type searchDocsInput struct {
	Query      string `json:"query" jsonschema:"words to look for, e.g. webhook secret, team strategy, preview token"`
	MaxResults int    `json:"max_results,omitempty" jsonschema:"most sections to return, 1 to 10; default 5"`
}

type docResult struct {
	Source  string `json:"source"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

func (t *toolset) searchDocs(ctx context.Context, _ *mcp.CallToolRequest, in searchDocsInput) (*mcp.CallToolResult, map[string]any, error) {
	if _, err := caller(ctx); err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(in.Query) == "" {
		return nil, nil, fmt.Errorf("query is required")
	}
	max := in.MaxResults
	if max == 0 {
		max = 5
	}
	if max < 1 || max > 10 {
		return nil, nil, fmt.Errorf("max_results must be between 1 and 10")
	}
	hits := searchDocs(in.Query, max)
	results := make([]docResult, 0, len(hits))
	for _, h := range hits {
		results = append(results, docResult{Source: h.source, Title: h.title, Content: h.text})
	}
	return nil, map[string]any{"results": results}, nil
}
