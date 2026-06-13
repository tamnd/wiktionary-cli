// Package wiktionary is the library behind the wikt command: the HTTP client,
// request shaping, and the typed data models for English Wiktionary.
//
// All calls go to the MediaWiki Action API at en.wiktionary.org/w/api.php.
// The API is open and requires no key.
package wiktionary

import (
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

const (
	defaultBaseURL   = "https://en.wiktionary.org"
	defaultUserAgent = "wikt/dev (+https://github.com/tamnd/wiktionary-cli)"
)

// ErrNotFound is returned when a page does not exist in Wiktionary.
var ErrNotFound = errors.New("page not found")

// Config holds constructor parameters for Client.
type Config struct {
	BaseURL   string
	UserAgent string
	Rate      time.Duration
	Retries   int
	Timeout   time.Duration
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		BaseURL:   defaultBaseURL,
		UserAgent: defaultUserAgent,
		Rate:      200 * time.Millisecond,
		Retries:   5,
		Timeout:   30 * time.Second,
	}
}

// Client talks to the Wiktionary MediaWiki API.
type Client struct {
	http      *http.Client
	baseURL   string
	userAgent string
	rate      time.Duration
	retries   int
	mu        sync.Mutex
	last      time.Time
}

// NewClient returns a Client configured from cfg.
func NewClient(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = defaultUserAgent
	}
	return &Client{
		http:      &http.Client{Timeout: cfg.Timeout},
		baseURL:   strings.TrimRight(cfg.BaseURL, "/"),
		userAgent: cfg.UserAgent,
		rate:      cfg.Rate,
		retries:   cfg.Retries,
	}
}

func (c *Client) apiURL() string { return c.baseURL + "/w/api.php" }

// get fetches rawURL with pacing and retries.
func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		body, retry, err := c.do(ctx, rawURL)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("get %s: %w", rawURL, lastErr)
}

func (c *Client) do(ctx context.Context, rawURL string) ([]byte, bool, error) {
	c.pace()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("http %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

func (c *Client) pace() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rate <= 0 {
		return
	}
	if wait := c.rate - time.Since(c.last); wait > 0 {
		time.Sleep(wait)
	}
	c.last = time.Now()
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

func (c *Client) getJSON(ctx context.Context, rawURL string, v any) error {
	body, err := c.get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", rawURL, err)
	}
	return nil
}

// ─── Define ──────────────────────────────────────────────────────────────────

// Definition is one definition line for a word.
type Definition struct {
	Word        string `json:"word"`
	PartOfSpeech string `json:"part_of_speech"`
	Number      int    `json:"number"`
	Text        string `json:"text"`
	URL         string `json:"url"`
}

// mwQueryResp is the outer shape of a MediaWiki action=query response.
type mwQueryResp struct {
	Query struct {
		Pages map[string]mwPage `json:"pages"`
	} `json:"query"`
}

type mwPage struct {
	PageID    int      `json:"pageid"`
	NS        int      `json:"ns"`
	Title     string   `json:"title"`
	Missing   string   `json:"missing"`
	Revisions []mwRev  `json:"revisions"`
}

type mwRev struct {
	Content string `json:"*"`
}

// Define fetches and parses English definitions for word.
func (c *Client) Define(ctx context.Context, word string) ([]Definition, error) {
	params := url.Values{}
	params.Set("action", "query")
	params.Set("titles", word)
	params.Set("prop", "revisions")
	params.Set("rvprop", "content")
	params.Set("format", "json")
	rawURL := c.apiURL() + "?" + params.Encode()

	var resp mwQueryResp
	if err := c.getJSON(ctx, rawURL, &resp); err != nil {
		return nil, err
	}

	for _, page := range resp.Query.Pages {
		if page.Missing == "" && len(page.Revisions) > 0 {
			wikitext := page.Revisions[0].Content
			defs := parseDefinitions(word, wikitext, c.baseURL)
			if len(defs) == 0 {
				return nil, ErrNotFound
			}
			return defs, nil
		}
	}
	return nil, ErrNotFound
}

// ─── Search ──────────────────────────────────────────────────────────────────

// SearchResult is one result from a srsearch query.
type SearchResult struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	URL     string `json:"url"`
}

type mwSearchResp struct {
	Query struct {
		Search []mwSearchHit `json:"search"`
	} `json:"query"`
}

type mwSearchHit struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// Search runs a full-text search and returns up to limit results.
func (c *Client) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	}
	params := url.Values{}
	params.Set("action", "query")
	params.Set("list", "search")
	params.Set("srsearch", query)
	params.Set("srlimit", fmt.Sprintf("%d", limit))
	params.Set("format", "json")
	rawURL := c.apiURL() + "?" + params.Encode()

	var resp mwSearchResp
	if err := c.getJSON(ctx, rawURL, &resp); err != nil {
		return nil, err
	}

	out := make([]SearchResult, 0, len(resp.Query.Search))
	for _, h := range resp.Query.Search {
		out = append(out, SearchResult{
			Title:   h.Title,
			Snippet: stripWikiMarkup(h.Snippet),
			URL:     c.pageURL(h.Title),
		})
	}
	return out, nil
}

// ─── Random ──────────────────────────────────────────────────────────────────

// RandomPage is one random Wiktionary entry.
type RandomPage struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type mwRandomResp struct {
	Query struct {
		Random []mwRandomItem `json:"random"`
	} `json:"query"`
}

type mwRandomItem struct {
	Title string `json:"title"`
}

// Random returns limit random Wiktionary main-namespace pages.
func (c *Client) Random(ctx context.Context, limit int) ([]RandomPage, error) {
	if limit <= 0 {
		limit = 5
	}
	params := url.Values{}
	params.Set("action", "query")
	params.Set("list", "random")
	params.Set("rnnamespace", "0")
	params.Set("rnlimit", fmt.Sprintf("%d", limit))
	params.Set("format", "json")
	rawURL := c.apiURL() + "?" + params.Encode()

	var resp mwRandomResp
	if err := c.getJSON(ctx, rawURL, &resp); err != nil {
		return nil, err
	}

	out := make([]RandomPage, 0, len(resp.Query.Random))
	for _, r := range resp.Query.Random {
		out = append(out, RandomPage{
			Title: r.Title,
			URL:   c.pageURL(r.Title),
		})
	}
	return out, nil
}

// ─── Suggest ─────────────────────────────────────────────────────────────────

// Suggestion is one autocomplete suggestion from opensearch.
type Suggestion struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Suggest returns autocomplete suggestions for prefix via opensearch.
func (c *Client) Suggest(ctx context.Context, prefix string, limit int) ([]Suggestion, error) {
	if limit <= 0 {
		limit = 10
	}
	params := url.Values{}
	params.Set("action", "opensearch")
	params.Set("search", prefix)
	params.Set("limit", fmt.Sprintf("%d", limit))
	params.Set("format", "json")
	rawURL := c.apiURL() + "?" + params.Encode()

	body, err := c.get(ctx, rawURL)
	if err != nil {
		return nil, err
	}

	// opensearch returns ["prefix", [titles], [descs], [urls]]
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode opensearch: %w", err)
	}
	if len(raw) < 4 {
		return nil, nil
	}

	var titles []string
	var urls []string
	if err := json.Unmarshal(raw[1], &titles); err != nil {
		return nil, fmt.Errorf("decode opensearch titles: %w", err)
	}
	if err := json.Unmarshal(raw[3], &urls); err != nil {
		return nil, fmt.Errorf("decode opensearch urls: %w", err)
	}

	out := make([]Suggestion, 0, len(titles))
	for i, t := range titles {
		u := ""
		if i < len(urls) {
			u = urls[i]
		}
		if u == "" {
			u = c.pageURL(t)
		}
		out = append(out, Suggestion{Title: t, URL: u})
	}
	return out, nil
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func (c *Client) pageURL(title string) string {
	return c.baseURL + "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
}

// partOfSpeechHeaders is the set of known POS header names in Wiktionary.
var partOfSpeechHeaders = map[string]bool{
	"Noun": true, "Verb": true, "Adjective": true, "Adverb": true,
	"Pronoun": true, "Preposition": true, "Conjunction": true,
	"Interjection": true, "Article": true, "Determiner": true,
	"Numeral": true, "Particle": true, "Postposition": true,
	"Prefix": true, "Suffix": true, "Infix": true, "Circumfix": true,
	"Affix": true, "Interfix": true, "Symbol": true, "Abbreviation": true,
	"Acronym": true, "Initialism": true, "Phrase": true, "Idiom": true,
	"Proverb": true, "Contraction": true, "Punctuation mark": true,
	"Letter": true, "Character": true, "Han character": true,
}

// parseDefinitions extracts English definitions from wikitext.
// It finds the ==English== section, then collects # definition lines under
// POS headers. POS headers appear at level 3 (===Noun===) on simple pages
// or at level 4 (====Noun====) on pages that use ===Etymology N=== grouping.
func parseDefinitions(word, wikitext, baseURL string) []Definition {
	lines := strings.Split(wikitext, "\n")

	inEnglish := false
	var defs []Definition
	currentPOS := ""
	posNum := 0 // counter within current POS section

	for _, line := range lines {
		// Detect ==Language== headers (exactly 2 equals signs on each side)
		if strings.HasPrefix(line, "==") && !strings.HasPrefix(line, "===") {
			h := strings.Trim(line, "= ")
			if h == "English" {
				inEnglish = true
			} else if inEnglish {
				break
			}
			continue
		}

		if !inEnglish {
			continue
		}

		// Detect ====POS==== (level 4) — most common on complex pages
		if strings.HasPrefix(line, "====") && !strings.HasPrefix(line, "=====") {
			h := strings.Trim(line, "= ")
			if partOfSpeechHeaders[h] {
				currentPOS = h
				posNum = 0
			} else {
				currentPOS = ""
			}
			continue
		}

		// Detect ===POS=== or ===Etymology N=== (level 3)
		if strings.HasPrefix(line, "===") && !strings.HasPrefix(line, "====") {
			h := strings.Trim(line, "= ")
			if partOfSpeechHeaders[h] {
				currentPOS = h
				posNum = 0
			} else {
				// Structural header: Etymology, Pronunciation, etc. — reset POS
				currentPOS = ""
				posNum = 0
			}
			continue
		}

		// Definition lines: start with exactly one "#" (not "##", "#:", "#*")
		if strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "#:") &&
			!strings.HasPrefix(line, "#*") && !strings.HasPrefix(line, "##") {
			if currentPOS == "" {
				continue
			}
			text := strings.TrimPrefix(line, "#")
			text = strings.TrimSpace(text)
			text = stripWikiMarkup(text)
			// Skip empty or single-punctuation lines (e.g. collapsed {{non-gloss}} wrappers)
			if text == "" || text == "." || text == ":" {
				continue
			}
			posNum++
			pageURL := baseURL + "/wiki/" + url.PathEscape(strings.ReplaceAll(word, " ", "_"))
			defs = append(defs, Definition{
				Word:         word,
				PartOfSpeech: currentPOS,
				Number:       posNum,
				Text:         text,
				URL:          pageURL,
			})
		}
	}
	return defs
}

// stripWikiMarkup removes common wiki markup from text.
// It handles [[links]], {{templates}}, ''italic'', '''bold''', and HTML tags.
func stripWikiMarkup(s string) string {
	// Remove HTML tags (e.g. from search snippets)
	s = stripHTMLTags(s)

	// Remove {{templates}} — may be nested; iterate until stable
	for strings.Contains(s, "{{") {
		start := strings.LastIndex(s, "{{")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], "}}")
		if end < 0 {
			break
		}
		s = s[:start] + s[start+end+2:]
	}

	// Replace [[link|text]] → text, [[link]] → link
	for strings.Contains(s, "[[") {
		start := strings.Index(s, "[[")
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], "]]")
		if end < 0 {
			break
		}
		inner := s[start+2 : start+end]
		// Take the text after | if present
		if idx := strings.LastIndex(inner, "|"); idx >= 0 {
			inner = inner[idx+1:]
		}
		s = s[:start] + inner + s[start+end+2:]
	}

	// Remove '''bold''' and ''italic'' markers
	s = strings.ReplaceAll(s, "'''", "")
	s = strings.ReplaceAll(s, "''", "")

	// Remove <ref>...</ref> and self-closing <ref ... />
	s = removeTagContent(s, "ref")

	// Collapse extra spaces
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

func stripHTMLTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = strings.ReplaceAll(out, "&amp;", "&")
	out = strings.ReplaceAll(out, "&lt;", "<")
	out = strings.ReplaceAll(out, "&gt;", ">")
	out = strings.ReplaceAll(out, "&quot;", `"`)
	out = strings.ReplaceAll(out, "&#39;", "'")
	out = strings.ReplaceAll(out, "&apos;", "'")
	return out
}

// removeTagContent removes <tag>...</tag> blocks from s.
func removeTagContent(s, tag string) string {
	open := "<" + tag
	close := "</" + tag + ">"
	for {
		start := strings.Index(s, open)
		if start < 0 {
			break
		}
		end := strings.Index(s[start:], close)
		if end < 0 {
			// self-closing or unclosed — just remove to next >
			gtIdx := strings.Index(s[start:], ">")
			if gtIdx < 0 {
				break
			}
			s = s[:start] + s[start+gtIdx+1:]
			continue
		}
		s = s[:start] + s[start+end+len(close):]
	}
	return s
}
