package apidocs

import (
	_ "embed"
	"fmt"
)

// UI assets, vendored from swagger-ui-dist (see ui/README.md).
var (
	//go:embed ui/swagger-ui-bundle.js
	BundleJS []byte
	//go:embed ui/swagger-ui.css
	CSS []byte
)

// Page is served at /api/docs; its relative links resolve under /api/.
const Page = `<!doctype html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>WhatC API</title>
<link rel="stylesheet" href="docs/swagger-ui.css">
</head>
<body>
<div id="swagger-ui"></div>
<script src="docs/swagger-ui-bundle.js"></script>
<script src="docs/init.js"></script>
</body>
</html>
`

// InitJS starts the UI. Requests can only be sent from the page when tryItOut is
// true, because they act on real data.
func InitJS(tryItOut bool) string {
	methods := "[]"
	if tryItOut {
		methods = "['get', 'post', 'put', 'delete']"
	}
	return fmt.Sprintf(`window.ui = SwaggerUIBundle({
  url: 'openapi.json',
  dom_id: '#swagger-ui',
  docExpansion: 'list',
  filter: true,
  validatorUrl: null,
  queryConfigEnabled: false,
  supportedSubmitMethods: %s
});
`, methods)
}
