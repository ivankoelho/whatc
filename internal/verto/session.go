// Package verto keeps one extension registered with a FreeSWITCH Verto server (JSON-RPC over
// a secure WebSocket). Signalling only: the SDP is produced and consumed by someone else.
package verto

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/safehttp"
)

const (
	requestTimeout = 10 * time.Second
	writeTimeout   = 5 * time.Second
	keepAlive      = 30 * time.Second
	readTimeout    = 2*keepAlive + 15*time.Second // the reply to the keep-alive resets it
	maxMessage     = 1 << 20
	loginRefused   = -32001
)

var (
	// ErrRefused: the provider does not accept the extension or its password. Never retried,
	// because repeating a refused login gets the address blocked.
	ErrRefused = errors.New("verto: login refused")
	errClosed  = errors.New("verto: not connected")
)

// Account is the extension to register.
type Account struct{ URL, Domain, Username, Password, Name string }

func (a Account) login() string { return a.Username + "@" + a.Domain }

// Events are called one at a time, from the goroutine that reads the socket: they must not
// wait for a reply of the provider.
type Events struct {
	Invite func(callID, number, name, sdp string)
	Bye    func(callID, cause string)
	// Ready follows every login, with the calls the provider kept through a reconnection.
	Ready func(kept []string)
	Down  func()
}

// Session is the registration. Run it once.
type Session struct {
	Account Account
	Events  Events
	Dialer  *websocket.Dialer // nil = PublicDialer
	Backoff []time.Duration   // nil = 1 s to 30 s

	mu      sync.Mutex // guards what follows and every write
	ws      *websocket.Conn
	nextID  int
	waiting map[int]chan error
	sessid  string
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *rpcError) Error() string { return fmt.Sprintf("verto: %d %s", e.Code, e.Message) }

type message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int            `json:"id,omitempty"`
	Method  string         `json:"method,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
	Result  map[string]any `json:"result,omitempty"`
	Error   *rpcError      `json:"error,omitempty"`
}

// PublicDialer refuses private addresses, checked at the moment of connection: the address of
// the telephony server is typed by an administrator of one organization, and here it is this
// server that connects to it.
func PublicDialer() *websocket.Dialer {
	d := &net.Dialer{Timeout: requestTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return safehttp.CheckAddr(ap.Addr())
	}}
	return &websocket.Dialer{NetDialContext: d.DialContext, HandshakeTimeout: requestTimeout}
}

// Run stays registered, reconnecting as needed, until ctx ends or the login is refused.
func (s *Session) Run(ctx context.Context) error {
	s.mu.Lock()
	s.sessid = uuid.NewString() // the same through reconnections: the provider hands the calls back to it
	s.mu.Unlock()
	if s.Dialer == nil {
		s.Dialer = PublicDialer()
	}
	if len(s.Backoff) == 0 {
		s.Backoff = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}
	}
	attempt := 0
	for {
		registered, err := s.connect(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrRefused) {
			return err
		}
		if registered {
			attempt = 0
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.Backoff[min(attempt, len(s.Backoff)-1)]):
		}
		attempt++
	}
}

// connect runs one connection to its end.
func (s *Session) connect(ctx context.Context) (registered bool, err error) {
	ws, _, err := s.Dialer.DialContext(ctx, s.Account.URL, nil)
	if err != nil {
		return false, err
	}
	ws.SetReadLimit(maxMessage)
	stop := context.AfterFunc(ctx, func() { _ = ws.Close() })
	defer stop()
	defer ws.Close() //nolint:errcheck

	s.mu.Lock()
	s.ws, s.waiting = ws, map[int]chan error{}
	s.mu.Unlock()
	readEnd := make(chan struct{})
	go func() {
		s.read(ws)
		close(readEnd)
	}()
	defer func() {
		_ = ws.Close()
		<-readEnd
		s.mu.Lock()
		s.ws = nil
		for _, w := range s.waiting {
			w <- errClosed
		}
		s.waiting = nil
		s.mu.Unlock()
		if registered && s.Events.Down != nil {
			s.Events.Down()
		}
	}()

	err = s.request("login", map[string]any{
		"login": s.Account.login(), "passwd": s.Account.Password, "loginParams": map[string]any{}, "userVariables": map[string]any{},
	})
	if err != nil {
		var refused *rpcError
		if errors.As(err, &refused) && refused.Code == loginRefused {
			return false, ErrRefused
		}
		return false, err
	}
	registered = true

	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for {
		select {
		case <-readEnd:
			return true, errClosed
		case <-tick.C:
			_, _ = s.send("echo", map[string]any{}) // any reply will do, even a refusal
		}
	}
}

func (s *Session) read(ws *websocket.Conn) {
	for {
		_ = ws.SetReadDeadline(time.Now().Add(readTimeout))
		_, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(raw, &m) != nil {
			continue // not for us: the server also speaks plain text now and then
		}
		if m.Method == "" {
			s.mu.Lock()
			if w, ok := s.waiting[m.ID]; ok {
				delete(s.waiting, m.ID)
				if m.Error != nil {
					w <- m.Error
				} else {
					w <- nil
				}
			}
			s.mu.Unlock()
			continue
		}
		if m.ID != 0 {
			s.mu.Lock()
			_ = s.write(message{ID: m.ID, Result: map[string]any{"method": m.Method}})
			s.mu.Unlock()
		}
		text := func(k string) string { v, _ := m.Params[k].(string); return v }
		id := text("callID")
		switch {
		case m.Method == "verto.invite" && id != "" && s.Events.Invite != nil:
			s.Events.Invite(id, text("caller_id_number"), text("caller_id_name"), text("sdp"))
		case m.Method == "verto.bye" && id != "" && s.Events.Bye != nil:
			s.Events.Bye(id, text("cause"))
		case m.Method == "verto.clientReady" && s.Events.Ready != nil:
			var kept []string
			list, _ := m.Params["reattached_sessions"].([]any)
			for _, v := range list {
				if id, ok := v.(string); ok {
					kept = append(kept, id)
				}
			}
			s.Events.Ready(kept)
		}
	}
}

// write must be called with the lock held.
func (s *Session) write(m message) error {
	if s.ws == nil {
		return errClosed
	}
	m.JSONRPC = "2.0"
	_ = s.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
	return s.ws.WriteJSON(m)
}

func (s *Session) send(method string, params map[string]any) (chan error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ws == nil {
		return nil, errClosed
	}
	s.nextID++
	params["sessid"] = s.sessid
	w := make(chan error, 1)
	s.waiting[s.nextID] = w
	if err := s.write(message{ID: s.nextID, Method: method, Params: params}); err != nil {
		delete(s.waiting, s.nextID)
		return nil, err
	}
	return w, nil
}

func (s *Session) request(method string, params map[string]any) error {
	w, err := s.send(method, params)
	if err != nil {
		return err
	}
	select {
	case err := <-w:
		return err
	case <-time.After(requestTimeout):
		return errors.New("verto: no reply from the provider")
	}
}

func (s *Session) dialog(callID, number string) map[string]any {
	name := s.Account.Name
	if name == "" {
		name = s.Account.Username
	}
	return map[string]any{
		"callID": callID, "destination_number": number, "remote_caller_id_number": number,
		"caller_id_name": name, "caller_id_number": s.Account.Username, "login": s.Account.login(),
		"useVideo": false, "useStereo": false, "screenShare": false,
	}
}

// Answer accepts an incoming call with the SDP of the device that will talk.
func (s *Session) Answer(callID, number, sdp string) error {
	return s.request("verto.answer", map[string]any{"sdp": sdp, "dialogParams": s.dialog(callID, number)})
}

// Bye ends or refuses a call. It does not wait for the reply: for this side the call is over.
func (s *Session) Bye(callID, number, cause string, code int) {
	_, _ = s.send("verto.bye", map[string]any{"cause": cause, "causeCode": code, "dialogParams": s.dialog(callID, number)})
}
