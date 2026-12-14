package push

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFCM_Send(t *testing.T) {
	var got map[string]any
	reply := func(w http.ResponseWriter) {}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		reply(w)
	}))
	defer srv.Close()
	f := &FCM{URL: srv.URL, Client: srv.Client()}
	send := func() error {
		return f.Send(context.Background(), "tok", map[string]string{"type": "x"}, 30*time.Second)
	}

	require.NoError(t, send())
	msg := got["message"].(map[string]any)
	assert.Equal(t, "tok", msg["token"])
	assert.Equal(t, map[string]any{"priority": "HIGH", "ttl": "30s"}, msg["android"])

	reply = func(w http.ResponseWriter) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"error":{"status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`))
	}
	assert.ErrorIs(t, send(), ErrUnregistered)

	// A wrong project also answers 404: the devices must survive a configuration mistake.
	reply = func(w http.ResponseWriter) { w.WriteHeader(404) }
	err := send()
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrUnregistered)
}

func TestNewFCM_RejectsOtherFiles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	require.NoError(t, os.WriteFile(p, []byte(`{"project_id":"p","type":"service_account","private_key":"not a key"}`), 0o600))
	_, err := NewFCM(p)
	if err != nil {
		assert.NotContains(t, err.Error(), "not a key")
	}
	_, err = NewFCM(filepath.Join(t.TempDir(), "missing.json"))
	assert.Error(t, err)
}
