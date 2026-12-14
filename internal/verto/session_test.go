package verto

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/shridarpatil/whatomate/internal/safehttp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func provider(t *testing.T, serve func(n int32, ws *websocket.Conn)) (string, *atomic.Int32) {
	t.Helper()
	n := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close() //nolint:errcheck
		serve(n.Add(1), ws)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http"), n
}

func TestSession_ARefusedLoginIsNotRetried(t *testing.T) {
	url, n := provider(t, func(_ int32, ws *websocket.Conn) {
		var m message
		_ = ws.ReadJSON(&m)
		_ = ws.WriteJSON(message{JSONRPC: "2.0", ID: m.ID, Error: &rpcError{Code: loginRefused, Message: "Authentication Failure"}})
		_ = ws.ReadJSON(&m)
	})
	s := &Session{Account: Account{URL: url}, Dialer: websocket.DefaultDialer, Backoff: []time.Duration{time.Millisecond}}
	assert.ErrorIs(t, s.Run(context.Background()), ErrRefused)
	assert.EqualValues(t, 1, n.Load())
}

func TestSession_ReconnectsWithTheSameSession(t *testing.T) {
	ids := make(chan string, 8)
	url, _ := provider(t, func(n int32, ws *websocket.Conn) {
		var m message
		if ws.ReadJSON(&m) != nil {
			return
		}
		id, _ := m.Params["sessid"].(string)
		ids <- id
		_ = ws.WriteJSON(message{JSONRPC: "2.0", ID: m.ID, Result: map[string]any{}})
		_ = ws.WriteMessage(websocket.TextMessage, []byte("not json"))
		if n == 1 {
			return // drops the connection
		}
		_ = ws.WriteJSON(message{JSONRPC: "2.0", ID: 1, Method: "verto.clientReady", Params: map[string]any{"reattached_sessions": []string{"c1"}}})
		for ws.ReadJSON(&m) == nil {
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	down, ready, ended := make(chan bool, 4), make(chan []string, 4), make(chan error, 1)
	s := &Session{Account: Account{URL: url}, Dialer: websocket.DefaultDialer, Backoff: []time.Duration{time.Millisecond},
		Events: Events{Down: func() { down <- true }, Ready: func(k []string) { ready <- k }}}
	go func() { ended <- s.Run(ctx) }()
	<-down
	assert.Equal(t, []string{"c1"}, <-ready)
	assert.Equal(t, <-ids, <-ids)
	cancel()
	select {
	case err := <-ended:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
	assert.Error(t, s.Answer("c1", "1", "sdp"), "no connection, no answer")
}

func TestPublicDialer_RefusesPrivateAddresses(t *testing.T) {
	url, n := provider(t, func(int32, *websocket.Conn) {})
	_, _, err := PublicDialer().Dial(url, nil)
	require.ErrorIs(t, err, safehttp.ErrBlockedAddress)
	assert.Zero(t, n.Load())
}
