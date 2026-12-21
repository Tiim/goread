// Package goread is GoRead's public entry point: it opens (and migrates) a
// GoRead SQLite database and returns an http.Handler serving the reader's web
// UI plus a background refresh scheduler.
//
// The standalone goread binary (cmd/goread) is built on this package, and a
// host application can use it to mount GoRead under a sub-path of its own
// server:
//
//	app, err := goread.New("data/goread.sqlite", goread.Options{BasePath: "/reader/"})
//	if err != nil { ... }
//	defer app.Close()
//	go app.Run(ctx)
//	mux.Handle("/reader/", authMiddleware(app.Handler()))
//
// GoRead has no authentication of its own: a host exposing it beyond
// localhost must put it behind its own.
package goread

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"time"

	"github.com/Tiim/goread/internal/db"
	"github.com/Tiim/goread/internal/feed"
	"github.com/Tiim/goread/internal/server"
)

// Options configures an App. The zero value serves GoRead at the root path
// with no CSRF integration, exactly like the standalone binary.
type Options struct {
	// BasePath is the URL path prefix GoRead is mounted under, e.g.
	// "/reader/". The handler expects requests with the prefix still in
	// place (mount it at the prefix without http.StripPrefix), and every
	// link, form action, redirect and asset URL it renders includes it.
	// Empty or "/" means the root.
	BasePath string

	// CSRFField and CSRFToken integrate with a host's CSRF protection that
	// checks a form field on state-changing requests (e.g. a
	// double-submit-cookie middleware): every GoRead form gets a hidden
	// CSRFField input carrying CSRFToken(r), and every other non-GET request
	// the UI makes (its hx-post buttons) sends the same field. Both must be
	// set to enable this.
	CSRFField string
	CSRFToken func(r *http.Request) string

	// HomeURL, when set, adds a link back to the host application (labeled
	// HomeLabel, default "Home") at the top of GoRead's sidebar.
	HomeURL   string
	HomeLabel string

	// ArticleActions are custom links shown above every article next to
	// "Open original", in this order, e.g. "Like" or "Reply" opening the
	// host's post editor for the article.
	ArticleActions []ArticleAction
}

// ArticleAction is a custom link shown above every article. URL builds the
// link for one article; it is used as-is (not prefixed with BasePath) and
// opens in a new tab. Return "" to hide the action for that article (e.g.
// when Article.URL is empty).
type ArticleAction struct {
	Label string
	URL   func(Article) string
}

// Article describes the article an ArticleAction is rendered for.
type Article struct {
	URL       string     // the article's link; empty if the feed gave none
	Title     string     // may be empty
	Author    string     // may be empty
	Published *time.Time // nil if unknown
	FeedTitle string
	FeedURL   string
	SiteURL   string // the feed's website; may be empty
}

// App is a GoRead instance backed by one SQLite database.
type App struct {
	db        *sql.DB
	scheduler *feed.Scheduler
	handler   http.Handler
}

// New opens the GoRead database at dbPath, creating and migrating it if
// needed, and prepares the web handler and refresh scheduler. Call Run to
// start refreshing feeds and Close when done.
func New(dbPath string, opts Options) (*App, error) {
	sqlDB, err := db.Open(dbPath)
	if err != nil {
		return nil, err
	}

	feeds := db.NewFeedRepo(sqlDB)
	articles := db.NewArticleRepo(sqlDB)
	refresher := feed.NewRefresher(feeds, articles)
	scheduler := feed.NewScheduler(feeds, refresher, feed.SchedulerInterval)

	h := server.NewHandlerWithConfig(feeds, articles, scheduler, sqlDB, server.Config{
		BasePath:  opts.BasePath,
		CSRFField: opts.CSRFField,
		CSRFToken: opts.CSRFToken,
		HomeURL:   opts.HomeURL,
		HomeLabel: opts.HomeLabel,

		ArticleActions: articleActions(opts.ArticleActions),
	})

	return &App{db: sqlDB, scheduler: scheduler, handler: h.Routes()}, nil
}

// articleActions converts the public ArticleActions to the server's.
func articleActions(actions []ArticleAction) []server.ArticleAction {
	var out []server.ArticleAction
	for _, a := range actions {
		if a.URL == nil {
			continue
		}
		build := a.URL
		out = append(out, server.ArticleAction{
			Label: a.Label,
			URL: func(sa server.ActionArticle) string {
				return build(Article(sa))
			},
		})
	}
	return out
}

// Handler returns the http.Handler serving GoRead's web UI and static
// assets. It serves server-sent event streams, so the http.ResponseWriter it
// is given (after any host middleware) must implement http.Flusher, either
// directly or via an Unwrap method (see http.ResponseController).
func (a *App) Handler() http.Handler {
	return a.handler
}

// Run refreshes due feeds in the background (one at a time) until ctx is
// cancelled. It blocks; run it in its own goroutine. A refresh already in
// progress when ctx is cancelled runs to completion before Run returns, so
// wait for Run to return before calling Close.
func (a *App) Run(ctx context.Context) {
	a.scheduler.Run(ctx)
}

// Backup writes a consistent snapshot of the database (a complete SQLite
// file) to w. It's safe to call while the app is serving requests and
// refreshing feeds.
func (a *App) Backup(w io.Writer) error {
	return db.Backup(a.db, w)
}

// Close closes the database.
func (a *App) Close() error {
	return a.db.Close()
}
