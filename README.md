# GoRead

GoRead is a lightweight, self-hosted RSS/Atom reader written in Go, for a single local user. It's distributed
as a single executable, uses SQLite as its only datastore, requires no authentication, and runs entirely on
`localhost`.

## Features

- Aggregates RSS and Atom feeds, with offline reading after sync
- Server-rendered UI (no JS framework, just HTMX)
- Full-text search across all articles
- Folders for organizing feeds
- OPML import/export
- Automatic favicon fetching
- Feed merge detection (when a feed permanently redirects to another already-tracked feed)
- SQLite backups (`GET /backup`)
- No external services, no authentication, no CGO

## Install

```bash
go install github.com/Tiim/goread/cmd/goread@latest
```

This installs a `goread` binary to your `$GOBIN` (or `$GOPATH/bin`). Make sure that directory is on your `PATH`.

## Usage

```bash
goread
```

On first run, GoRead creates its SQLite database, starts an HTTP server on `localhost` (starting at port
`8080`, incrementing if that port is busy), and opens your default browser to the UI. Feed refreshing happens
automatically in the background.

The database location is OS-specific (XDG data dir on Linux, `~/Library/Application Support/goread` on macOS,
`%LOCALAPPDATA%\goread` on Windows). Override it with the `GOREAD_DB_PATH` environment variable.

## Embedding

GoRead can also be mounted inside another Go web application. The `github.com/Tiim/goread` package opens a
database and returns an `http.Handler` plus a background refresh loop:

```go
app, err := goread.New("data/goread.sqlite", goread.Options{
	BasePath:  "/reader/",                  // every link, form and asset URL is prefixed with this
	CSRFField: "csrf_token",                // optional: echo the host's CSRF token in forms and hx-post requests
	CSRFToken: func(r *http.Request) string { return tokenFrom(r) },
	HomeURL:   "/",                         // optional: link back to the host app in the sidebar
	HomeLabel: "Back to app",
	ArticleActions: []goread.ArticleAction{   // optional: custom links shown above every article
		{Label: "Like", URL: func(a goread.Article) string {
			if a.URL == "" {
				return "" // hide the action for this article
			}
			return "https://example.com/new-post?like_of=" + url.QueryEscape(a.URL)
		}},
	},
})
if err != nil {
	log.Fatal(err)
}
defer app.Close()
go app.Run(ctx)                                       // refreshes due feeds until ctx is cancelled
mux.Handle("/reader/", requireLogin(app.Handler()))   // mount without http.StripPrefix
```

GoRead has no authentication of its own, so the host must put the handler behind its own login. Its pages
send `Content-Security-Policy` with `frame-ancestors 'self'` because the article pane is a same-origin
`<iframe>`; a host that sets `X-Frame-Options: DENY` must relax that to `SAMEORIGIN` for GoRead's routes. The
live sidebar uses server-sent events, so any `ResponseWriter` wrapper the host adds must support flushing
(directly or through an `Unwrap` method). `app.Backup(w)` writes a consistent snapshot of the database.

`ArticleActions` adds links such as "Like" or "Reply" next to "Open original" above each article. Each
action's `URL` function gets the article (link, title, author, date, feed) and returns the link target, used
as-is and opened in a new tab; returning `""` hides the action for that article.

## Development

```bash
go build ./...      # build everything
go vet ./...         # static checks
gofmt -l .            # list files needing formatting (should be empty)
go test ./...        # run all tests
go run ./cmd/goread   # run the server locally
```

See `docs/spec.md` for the full requirements specification and `docs/phases.md` for the implementation plan.

### Releases

CI (`.github/workflows/ci.yml`) builds, vets, checks formatting and runs the tests on every pull request and
push to `main`. After a merge to `main` passes, [semantic-release](https://semantic-release.gitbook.io/) reads
the new commits, picks the next version and creates a `vX.Y.Z` tag plus a GitHub release. It relies on
[Conventional Commits](https://www.conventionalcommits.org/) in the commit messages (or squash-merge PR titles):

- `fix:`, `docs:`, `chore:`, `ci:`, `build:`, `refactor:`, `style:`, `test:`, `perf:`, `revert:` → patch release
- `feat: ...` → minor release
- `feat!: ...` or a `BREAKING CHANGE:` footer → major release
- commits without a conventional type prefix → no release
