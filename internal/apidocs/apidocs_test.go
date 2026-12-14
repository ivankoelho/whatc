package apidocs

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The spec is written by hand-maintained data, so it is checked against the
// router: a route added or removed in a documented area must show up here.
func TestSpecMatchesRoutes(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(Spec, &spec))

	documented := []string{}
	for path, methods := range spec.Paths {
		for method := range methods {
			documented = append(documented, strings.ToUpper(method)+" /api"+path)
		}
	}

	main, err := os.ReadFile("../../cmd/whatomate/main.go")
	require.NoError(t, err)
	re := regexp.MustCompile(`g\.(GET|POST|PUT|DELETE)\("(/api/(?:contacts|messages|occurrences)(?:/[^"]*)?)"`)
	registered := []string{}
	for _, m := range re.FindAllStringSubmatch(string(main), -1) {
		registered = append(registered, m[1]+" "+m[2])
	}

	require.NotEmpty(t, registered)
	assert.ElementsMatch(t, registered, documented)
}

func TestInitJSTryItOut(t *testing.T) {
	assert.Contains(t, InitJS(false), "supportedSubmitMethods: []")
	assert.Contains(t, InitJS(true), "supportedSubmitMethods: ['get', 'post', 'put', 'delete']")
}
