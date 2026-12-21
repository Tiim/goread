package goread_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tiim/goread"
	"github.com/Tiim/goread/internal/db"
	"github.com/Tiim/goread/internal/model"
)

func newApp(t *testing.T, opts goread.Options) *goread.App {
	t.Helper()
	app, err := goread.New(filepath.Join(t.TempDir(), "goread.sqlite"), opts)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() { app.Close() })
	return app
}

func TestApp_ServesUIUnderBasePath(t *testing.T) {
	app := newApp(t, goread.Options{BasePath: "/reader/"})

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/reader/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `href="/reader/static/style.css"`) {
		t.Errorf("stylesheet not under base path: %s", body)
	}
}

func TestApp_Backup(t *testing.T) {
	app := newApp(t, goread.Options{})
	var buf bytes.Buffer
	if err := app.Backup(&buf); err != nil {
		t.Fatalf("Backup() error = %v", err)
	}
	if !bytes.HasPrefix(buf.Bytes(), []byte("SQLite format 3\x00")) {
		t.Errorf("backup is not an SQLite file")
	}
}

func TestApp_RunStopsOnCancel(t *testing.T) {
	app := newApp(t, goread.Options{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		app.Run(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

// unwrapOnlyWriter hides the underlying writer's Flush method, like a host
// application's logging/status-capturing middleware that only offers
// Unwrap.
type unwrapOnlyWriter struct{ w http.ResponseWriter }

func (u *unwrapOnlyWriter) Header() http.Header         { return u.w.Header() }
func (u *unwrapOnlyWriter) Write(b []byte) (int, error) { return u.w.Write(b) }
func (u *unwrapOnlyWriter) WriteHeader(code int)        { u.w.WriteHeader(code) }
func (u *unwrapOnlyWriter) Unwrap() http.ResponseWriter { return u.w }

func TestApp_EventStreamsThroughWrappingWriter(t *testing.T) {
	app := newApp(t, goread.Options{BasePath: "/reader/"})
	h := app.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&unwrapOnlyWriter{w}, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/reader/feed-tree/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil {
		t.Fatalf("read first event: %v", err)
	}
	if !strings.HasPrefix(line, "data: ") {
		t.Errorf("first line = %q, want an SSE data line", line)
	}
}

func TestApp_ArticleActions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "goread.sqlite")
	sqlDB, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml", SiteURL: "https://example.com"}
	if err := db.NewFeedRepo(sqlDB).Create(f); err != nil {
		t.Fatal(err)
	}
	a := &model.Article{FeedID: f.ID, Title: "Post", Link: "https://example.com/post"}
	if err := db.NewArticleRepo(sqlDB).Create(a); err != nil {
		t.Fatal(err)
	}
	sqlDB.Close()

	var got goread.Article
	app, err := goread.New(path, goread.Options{BasePath: "/reader/", ArticleActions: []goread.ArticleAction{
		{Label: "Like", URL: func(a goread.Article) string {
			got = a
			return "https://cms.example/like?url=" + url.QueryEscape(a.URL)
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })

	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/reader/feeds/%d/articles/%d", f.ID, a.ID), nil))
	if want := `href="https://cms.example/like?url=https%3A%2F%2Fexample.com%2Fpost"`; !strings.Contains(rec.Body.String(), want) {
		t.Errorf("page lacks %s", want)
	}
	want := goread.Article{URL: a.Link, Title: "Post", FeedTitle: "Feed", FeedURL: f.FeedURL, SiteURL: f.SiteURL}
	if got != want {
		t.Errorf("URL got %+v, want %+v", got, want)
	}
}
