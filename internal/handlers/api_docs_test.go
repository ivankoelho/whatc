package handlers_test

import (
	"testing"

	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
)

func TestAPIDocs_TryItOutOnlyWhereLabelled(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	user := testutil.CreateTestUser(t, app.DB, org.ID)

	for label, want := range map[string]string{
		"":            "supportedSubmitMethods: []",
		"Treinamento": "supportedSubmitMethods: ['get'",
	} {
		app.Config.App.EnvironmentLabel = label
		req := testutil.NewGETRequest(t)
		testutil.SetAuthContext(req, org.ID, user.ID)
		require.NoError(t, app.GetAPIDocsInit(req))
		assert.Contains(t, string(testutil.GetResponseBody(req)), want)
	}
}

func TestAPIDocs_RequiresAuth(t *testing.T) {
	app := newTestApp(t)
	req := testutil.NewGETRequest(t)

	require.NoError(t, app.GetAPIDocs(req))

	assert.Equal(t, fasthttp.StatusUnauthorized, testutil.GetResponseStatusCode(req))
}
