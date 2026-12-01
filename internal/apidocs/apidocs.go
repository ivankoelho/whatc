// Package apidocs holds the OpenAPI description of the public API.
package apidocs

import _ "embed"

// Spec is the OpenAPI 3 document for the contacts, messages and protocols routes.
//
//go:embed openapi.json
var Spec []byte
