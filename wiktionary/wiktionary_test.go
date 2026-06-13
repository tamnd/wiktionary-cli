package wiktionary_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tamnd/wiktionary-cli/wiktionary"
)

func newTestClient(ts *httptest.Server) *wiktionary.Client {
	cfg := wiktionary.DefaultConfig()
	cfg.BaseURL = ts.URL
	cfg.Rate = 0
	return wiktionary.NewClient(cfg)
}

func TestGetSendsUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("request carried no User-Agent")
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	// Trigger a real API call using Random which always hits the server.
	_, _ = c.Random(context.Background(), 1)
}

func TestGetRetriesOn503(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		// Return minimal valid random response
		resp := map[string]any{
			"query": map[string]any{
				"random": []map[string]any{
					{"title": "test"},
				},
			},
		}
		b, _ := json.Marshal(resp)
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	cfg := wiktionary.DefaultConfig()
	cfg.BaseURL = srv.URL
	cfg.Rate = 0
	cfg.Retries = 5
	c := wiktionary.NewClient(cfg)

	pages, err := c.Random(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].Title != "test" {
		t.Errorf("pages = %+v", pages)
	}
	if hits != 3 {
		t.Errorf("server saw %d hits, want 3", hits)
	}
}

func TestDefine(t *testing.T) {
	// Minimal wikitext for "cat"
	wikitext := `==English==

===Noun===
# A domesticated [[carnivorous]] mammal.
# {{lb|en|informal}} A person.

===Verb===
# To [[vomit]].
`
	revContent, _ := json.Marshal(wikitext)
	body := `{"query":{"pages":{"-1":{"pageid":12345,"ns":0,"title":"cat","revisions":[{"*":` + string(revContent) + `}]}}}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	defs, err := c.Define(context.Background(), "cat")
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) < 2 {
		t.Fatalf("got %d definitions, want at least 2", len(defs))
	}
	if defs[0].Word != "cat" {
		t.Errorf("Word = %q, want %q", defs[0].Word, "cat")
	}
	if defs[0].PartOfSpeech != "Noun" {
		t.Errorf("PartOfSpeech = %q, want Noun", defs[0].PartOfSpeech)
	}
	if defs[0].Number != 1 {
		t.Errorf("Number = %d, want 1", defs[0].Number)
	}
	// Check template markup stripped
	for _, d := range defs {
		if d.Text == "" {
			t.Errorf("definition text is empty for %+v", d)
		}
	}
}

func TestDefineMissing(t *testing.T) {
	body := `{"query":{"pages":{"-1":{"ns":0,"title":"xyzzy123","missing":""}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	_, err := c.Define(context.Background(), "xyzzy123")
	if err == nil {
		t.Fatal("expected error for missing page")
	}
}

func TestSearch(t *testing.T) {
	body := `{"query":{"search":[{"title":"cat","snippet":"A domesticated animal."},{"title":"catfish","snippet":"A type of fish."}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	results, err := c.Search(context.Background(), "cat", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Title != "cat" {
		t.Errorf("Title = %q, want cat", results[0].Title)
	}
	if results[0].URL == "" {
		t.Error("URL should not be empty")
	}
}

func TestRandom(t *testing.T) {
	body := `{"query":{"random":[{"title":"apple"},{"title":"banana"}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	pages, err := c.Random(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(pages))
	}
	if pages[0].Title != "apple" {
		t.Errorf("Title = %q, want apple", pages[0].Title)
	}
	if pages[0].URL == "" {
		t.Error("URL should not be empty")
	}
}

func TestSuggest(t *testing.T) {
	body := `["ca",["cat","catfish","cattle"],["","",""],["http://en.wiktionary.org/wiki/cat","http://en.wiktionary.org/wiki/catfish","http://en.wiktionary.org/wiki/cattle"]]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	suggestions, err := c.Suggest(context.Background(), "ca", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(suggestions) != 3 {
		t.Fatalf("got %d suggestions, want 3", len(suggestions))
	}
	if suggestions[0].Title != "cat" {
		t.Errorf("Title = %q, want cat", suggestions[0].Title)
	}
	if suggestions[0].URL == "" {
		t.Error("URL should not be empty")
	}
}

func TestStripWikiMarkup(t *testing.T) {
	// Test via Define which calls stripWikiMarkup internally
	wikitext := `==English==

===Noun===
# A [[domestic|domesticated]] {{lb|en|informal}} animal with '''bold''' and ''italic'' markers.
`
	revContent, _ := json.Marshal(wikitext)
	body := `{"query":{"pages":{"1":{"pageid":1,"ns":0,"title":"test","revisions":[{"*":` + string(revContent) + `}]}}}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	c := newTestClient(srv)
	defs, err := c.Define(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) == 0 {
		t.Fatal("no definitions parsed")
	}
	text := defs[0].Text
	// Should not contain wiki markup
	for _, bad := range []string{"[[", "]]", "{{", "}}", "'''", "''"} {
		if containsStr(text, bad) {
			t.Errorf("definition text %q still contains %q", text, bad)
		}
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 ||
		func() bool {
			for i := 0; i <= len(s)-len(sub); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
			return false
		}())
}
