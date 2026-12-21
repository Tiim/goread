package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Tiim/goread/internal/db"
	"github.com/Tiim/goread/internal/model"
)

func newEmbeddedTestHandler(t *testing.T, cfg Config) (*Handler, *db.FeedRepo, *db.ArticleRepo) {
	t.Helper()
	sqlDB, err := db.Open(filepath.Join(t.TempDir(), "test.sqlite"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	feeds := db.NewFeedRepo(sqlDB)
	articles := db.NewArticleRepo(sqlDB)
	return NewHandlerWithConfig(feeds, articles, nil, sqlDB, cfg), feeds, articles
}

func TestNormalizeBasePath(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"/":         "",
		"/reader/":  "/reader",
		"/reader":   "/reader",
		"reader":    "/reader",
		"/a/b/":     "/a/b",
		"//reader/": "/reader",
	} {
		if got := normalizeBasePath(in); got != want {
			t.Errorf("normalizeBasePath(%q) = %q, want %q", in, got, want)
		}
	}
}

// urlAttr matches every URL-valued attribute the templates render.
var urlAttr = regexp.MustCompile(`\b(href|src|action|hx-post|sse-connect)="([^"]*)"`)

func TestBasePath_PrefixesEveryRenderedURL(t *testing.T) {
	h, feeds, articles := newEmbeddedTestHandler(t, Config{BasePath: "/reader/"})

	mergeTarget := &model.Feed{Title: "Other", FeedURL: "https://other.example.com/feed.xml"}
	if err := feeds.Create(mergeTarget); err != nil {
		t.Fatal(err)
	}
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml", Favicon: []byte("x"), MergeCandidateID: &mergeTarget.ID}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}
	a := &model.Article{FeedID: f.ID, Title: "Post", Link: "https://example.com/post"}
	if err := articles.Create(a); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"/reader/",
		"/reader/feeds/" + itoa(f.ID) + "/articles/" + itoa(a.ID),
		"/reader/feeds/" + itoa(f.ID) + "/edit",
		"/reader/feeds/" + itoa(f.ID) + "/merge",
		"/reader/search?q=post",
	} {
		rec := httptest.NewRecorder()
		h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, want 200", path, rec.Code)
		}
		matches := urlAttr.FindAllStringSubmatch(rec.Body.String(), -1)
		if len(matches) == 0 {
			t.Fatalf("GET %s: no URLs found", path)
		}
		for _, m := range matches {
			u := m[2]
			if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "#") {
				continue // external links and in-page anchors
			}
			if !strings.HasPrefix(u, "/reader/") {
				t.Errorf("GET %s: %s=%q is not under /reader/", path, m[1], u)
			}
		}
	}
}

func TestBasePath_StaticAndRedirectsUnderPrefix(t *testing.T) {
	h, feeds, _ := newEmbeddedTestHandler(t, Config{BasePath: "/reader"})

	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reader/static/style.css", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("static under prefix: status = %d, want 200", rec.Code)
	}

	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml"}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reader/feeds/"+itoa(f.ID)+"/merge", nil))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("merge without candidate: status = %d, want 303", rec.Code)
	}
	if loc, want := rec.Header().Get("Location"), "/reader/feeds/"+itoa(f.ID); loc != want {
		t.Errorf("Location = %q, want %q", loc, want)
	}
}

func TestBasePath_ProxiedImagesUnderPrefix(t *testing.T) {
	h, feeds, articles := newEmbeddedTestHandler(t, Config{BasePath: "/reader/"})
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml"}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}
	a := &model.Article{FeedID: f.ID, Title: "Post", Content: `<img src="https://example.com/cat.png">`}
	if err := articles.Create(a); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reader/feeds/"+itoa(f.ID)+"/articles/"+itoa(a.ID)+"/content", nil))
	if !strings.Contains(rec.Body.String(), `src="/reader/proxy/image?url=`) {
		t.Errorf("image not proxied under prefix: %s", rec.Body.String())
	}
}

func TestCSRF_TokenRenderedIntoFormsAndApp(t *testing.T) {
	h, feeds, _ := newEmbeddedTestHandler(t, Config{
		CSRFField: "csrf_token",
		CSRFToken: func(r *http.Request) string { return "tok-" + r.Header.Get("X-Test") },
	})
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml"}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/", "/feeds/" + itoa(f.ID) + "/edit"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Test", "abc")
		rec := httptest.NewRecorder()
		h.Routes().ServeHTTP(rec, req)
		body := rec.Body.String()

		forms := strings.Count(body, `method="post"`)
		inputs := strings.Count(body, `<input type="hidden" name="csrf_token" value="tok-abc">`)
		if forms == 0 || inputs != forms {
			t.Errorf("GET %s: %d POST forms but %d CSRF inputs", path, forms, inputs)
		}
		if !strings.Contains(body, `data-csrf-field="csrf_token" data-csrf-token="tok-abc"`) {
			t.Errorf("GET %s: #app lacks CSRF data attributes", path)
		}
	}
}

func TestCSRF_NothingRenderedWithoutConfig(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	if strings.Contains(body, `type="hidden"`) || strings.Contains(body, "data-csrf") {
		t.Errorf("standalone page renders CSRF markup: %s", body)
	}
}

func TestHomeLink(t *testing.T) {
	h, _, _ := newEmbeddedTestHandler(t, Config{HomeURL: "/", HomeLabel: "Host app"})
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(rec.Body.String(), `<a href="/" hx-boost="false">&larr; Host app</a>`) {
		t.Errorf("home link missing: %s", rec.Body.String())
	}

	h, _, _ = newTestHandler(t)
	rec = httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if strings.Contains(rec.Body.String(), "home-link") {
		t.Errorf("standalone page renders a home link")
	}
}
