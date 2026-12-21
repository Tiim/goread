package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Tiim/goread/internal/model"
)

// postHTMX sends a boosted-form/hx-post style POST, as htmx would.
func postHTMX(h *Handler, path string, form url.Values) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	h.Routes().ServeHTTP(rec, req)
	return rec
}

// #app has hx-push-url="true", so every POST that renders a page must tell
// htmx which GET URL to put in the address bar; otherwise the POST endpoint
// (which has no GET route) ends up in history and breaks on reload.
func TestPOSTHandlers_PushCanonicalGetURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel><title>Added</title></channel></rss>`))
	}))
	defer srv.Close()

	h, feeds, articles := newTestHandler(t)
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml"}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}
	a := &model.Article{FeedID: f.ID, Title: "Post", GUID: "1"}
	if err := articles.Create(a); err != nil {
		t.Fatal(err)
	}
	feedPath := "/feeds/" + itoa(f.ID)
	articlePath := feedPath + "/articles/" + itoa(a.ID)

	rec := postHTMX(h, "/feeds", url.Values{"url": {srv.URL}})
	added, err := feeds.GetByURL(srv.URL)
	if err != nil {
		t.Fatalf("GetByURL() error = %v, body: %s", err, rec.Body.String())
	}
	if got, want := rec.Header().Get("HX-Push-Url"), "/feeds/"+itoa(added.ID); got != want {
		t.Errorf("POST /feeds: HX-Push-Url = %q, want %q", got, want)
	}

	for _, tc := range []struct {
		path string
		form url.Values
		want string
	}{
		{feedPath + "/edit", url.Values{"feed_url": {f.FeedURL}, "folder": {"News"}}, feedPath},
		{articlePath + "/read", url.Values{"read": {"false"}}, articlePath},
		{feedPath + "/mark-all-read", url.Values{}, feedPath},
		{feedPath + "/mark-all-read", url.Values{"articleID": {itoa(a.ID)}}, articlePath},
		{feedPath + "/refresh", url.Values{}, feedPath},
		{feedPath + "/edit", url.Values{"feed_url": {""}}, "false"}, // validation error: keep current URL
		{feedPath + "/delete", url.Values{}, "/"},
	} {
		rec := postHTMX(h, tc.path, tc.form)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s: status = %d, want 200", tc.path, rec.Code)
		}
		if got := rec.Header().Get("HX-Push-Url"); got != tc.want {
			t.Errorf("POST %s %v: HX-Push-Url = %q, want %q", tc.path, tc.form, got, tc.want)
		}
	}
}

func TestPOSTHandlers_AddFeedErrorKeepsCurrentURL(t *testing.T) {
	h, _, _ := newTestHandler(t)
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	rec := postHTMX(h, "/feeds", url.Values{"url": {closedURL}})
	if got := rec.Header().Get("HX-Push-Url"); got != "false" {
		t.Errorf("HX-Push-Url = %q, want %q", got, "false")
	}
}

func TestGETHandlers_DoNotOverridePushURL(t *testing.T) {
	h, _, _ := newTestHandler(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("HX-Request", "true")
	h.Routes().ServeHTTP(rec, req)
	if got := rec.Header().Get("HX-Push-Url"); got != "" {
		t.Errorf("GET /: HX-Push-Url = %q, want unset", got)
	}
}

func TestBasePath_PushURLUnderPrefix(t *testing.T) {
	h, feeds, _ := newEmbeddedTestHandler(t, Config{BasePath: "/reader"})
	f := &model.Feed{Title: "Feed", FeedURL: "https://example.com/feed.xml"}
	if err := feeds.Create(f); err != nil {
		t.Fatal(err)
	}

	rec := postHTMX(h, "/reader/feeds/"+itoa(f.ID)+"/mark-all-read", url.Values{})
	if got, want := rec.Header().Get("HX-Push-Url"), "/reader/feeds/"+itoa(f.ID); got != want {
		t.Errorf("mark-all-read: HX-Push-Url = %q, want %q", got, want)
	}
	rec = postHTMX(h, "/reader/feeds/"+itoa(f.ID)+"/delete", url.Values{})
	if got, want := rec.Header().Get("HX-Push-Url"), "/reader/"; got != want {
		t.Errorf("delete: HX-Push-Url = %q, want %q", got, want)
	}
}
