// htmx's default indicator CSS is injected as an inline <style> tag, which
// pageCSP's style-src 'self' blocks; the equivalent rules are defined in
// style.css instead (see .htmx-indicator there), so turn off the injection
// attempt to avoid a wasted CSP violation on every page load.
htmx.config.includeIndicatorStyles = false;

// When GoRead is embedded in a host application that enforces CSRF
// protection (server.Config.CSRFField/CSRFToken), #app carries the host's
// token as data attributes. Forms already include it as a hidden field; this
// adds it to every other state-changing htmx request too (the hx-post
// buttons: refresh, delete, mark read, ...), which have no form of their own.
// GET requests never get it, so the token can't leak into URLs or history.
document.addEventListener("htmx:configRequest", function (evt) {
  if (evt.detail.verb === "get") {
    return;
  }
  var app = document.getElementById("app");
  if (!app || !app.dataset.csrfField || !app.dataset.csrfToken) {
    return;
  }
  evt.detail.parameters[app.dataset.csrfField] = app.dataset.csrfToken;
});
