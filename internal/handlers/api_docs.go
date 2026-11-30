package handlers

import (
	"github.com/shridarpatil/whatomate/internal/apidocs"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// The API documentation sits under /api, so the global auth middleware requires a
// session or an API key.

func (a *App) serveAPIDoc(r *fastglue.Request, contentType string, body []byte) error {
	if _, _, err := a.getOrgAndUserID(r); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	r.RequestCtx.SetContentType(contentType)
	r.RequestCtx.Response.Header.Set("Content-Security-Policy",
		"default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
	r.RequestCtx.SetBody(body)
	return nil
}

// GetOpenAPISpec serves the API description.
func (a *App) GetOpenAPISpec(r *fastglue.Request) error {
	return a.serveAPIDoc(r, "application/json; charset=utf-8", apidocs.Spec)
}

// GetAPIDocs serves the Swagger UI page.
func (a *App) GetAPIDocs(r *fastglue.Request) error {
	return a.serveAPIDoc(r, "text/html; charset=utf-8", []byte(apidocs.Page))
}

// GetAPIDocsScript serves the Swagger UI bundle.
func (a *App) GetAPIDocsScript(r *fastglue.Request) error {
	return a.serveAPIDoc(r, "text/javascript; charset=utf-8", apidocs.BundleJS)
}

// GetAPIDocsStyle serves the Swagger UI stylesheet.
func (a *App) GetAPIDocsStyle(r *fastglue.Request) error {
	return a.serveAPIDoc(r, "text/css; charset=utf-8", apidocs.CSS)
}

// GetAPIDocsInit serves the UI settings. Sending requests from the page is only
// enabled where the installation is labelled (training), never in production.
func (a *App) GetAPIDocsInit(r *fastglue.Request) error {
	tryItOut := a.Config.App.EnvironmentLabel != ""
	return a.serveAPIDoc(r, "text/javascript; charset=utf-8", []byte(apidocs.InitJS(tryItOut)))
}
