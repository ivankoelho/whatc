//go:build spike

// Phase 0 of the Android app: proves that a call offered by the provider to a Verto session
// held by the server can be answered by another device. The server only relays the signalling;
// the voice goes straight from the device (index.html) to the provider.
//
//	go run -tags spike ./docs/superpowers/spikes/android-phase0 -config preview.toml
//
// Throwaway code, for one extension on one machine. The password is read from the database,
// never printed and never sent to the page.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/models"
)

//go:embed index.html
var page []byte

type account struct{ wss, domain, username, password string }

type message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int            `json:"id,omitempty"`
	Method  string         `json:"method,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
	Result  map[string]any `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type call struct {
	id, number, sdp string
	device          string // who answered; empty while it rings
}

// gateway holds the extension's session with the provider.
type gateway struct {
	mu      sync.Mutex
	ws      *websocket.Conn
	acc     account
	sessid  string
	nextID  int
	waiting map[int]chan error
	call    *call
	status  string
	devices map[chan string]bool
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// tell sends an event to every device; here it stands for the push notification.
func (g *gateway) tell(event string, data map[string]any) {
	b, _ := json.Marshal(data)
	for d := range g.devices {
		select {
		case d <- fmt.Sprintf("event: %s\ndata: %s\n\n", event, b):
		default:
		}
	}
}

func (g *gateway) setStatus(s string) {
	g.status = s
	log.Print("extension: ", s)
	g.tell("status", map[string]any{"status": s})
}

func (g *gateway) connect(acc account) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.ws != nil {
		return errors.New("already connected")
	}
	ws, _, err := (&websocket.Dialer{HandshakeTimeout: 10 * time.Second}).Dial(acc.wss, nil)
	if err != nil {
		return err
	}
	g.ws, g.acc, g.sessid, g.waiting = ws, acc, uuid.NewString(), map[int]chan error{}
	go g.read(ws)
	done := g.send("login", map[string]any{"login": acc.username + "@" + acc.domain, "passwd": acc.password, "loginParams": map[string]any{}, "userVariables": map[string]any{}})
	g.mu.Unlock()
	err = wait(done)
	g.mu.Lock()
	if err != nil { // one attempt only: repeating a refused password gets the address blocked
		_ = ws.Close()
		return err
	}
	g.setStatus("registered")
	go g.keepAlive(ws)
	return nil
}

func (g *gateway) keepAlive(ws *websocket.Conn) {
	for range time.Tick(30 * time.Second) {
		g.mu.Lock()
		if g.ws != ws {
			g.mu.Unlock()
			return
		}
		g.send("echo", map[string]any{})
		g.mu.Unlock()
	}
}

// send must be called with the lock held.
func (g *gateway) send(method string, params map[string]any) chan error {
	done := make(chan error, 1)
	if g.ws == nil {
		done <- errors.New("not connected")
		return done
	}
	g.nextID++
	g.waiting[g.nextID] = done
	params["sessid"] = g.sessid
	if err := g.ws.WriteJSON(message{JSONRPC: "2.0", ID: g.nextID, Method: method, Params: params}); err != nil {
		delete(g.waiting, g.nextID)
		done <- err
	}
	return done
}

func wait(done chan error) error {
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		return errors.New("the provider did not reply")
	}
}

func (g *gateway) dialog(method string, c *call, extra map[string]any) chan error {
	extra["dialogParams"] = map[string]any{
		"callID": c.id, "destination_number": c.number, "remote_caller_id_number": c.number,
		"caller_id_name": g.acc.username, "caller_id_number": g.acc.username,
		"login": g.acc.username + "@" + g.acc.domain, "useVideo": false, "useStereo": false, "screenShare": false,
	}
	return g.send(method, extra)
}

func (g *gateway) read(ws *websocket.Conn) {
	for {
		var m message
		if err := ws.ReadJSON(&m); err != nil {
			g.mu.Lock()
			if g.ws == ws {
				for _, d := range g.waiting {
					select {
					case d <- errors.New("connection closed"):
					default:
					}
				}
				g.ws = nil
				g.end("CONNECTION_LOST")
				g.setStatus("offline")
			}
			g.mu.Unlock()
			return
		}
		g.mu.Lock()
		g.receive(m)
		g.mu.Unlock()
	}
}

func (g *gateway) receive(m message) {
	if m.Method == "" {
		if done, ok := g.waiting[m.ID]; ok {
			delete(g.waiting, m.ID)
			if m.Error != nil {
				done <- fmt.Errorf("%d %s", m.Error.Code, m.Error.Message)
			} else {
				done <- nil
			}
		}
		return
	}
	if m.ID != 0 {
		_ = g.ws.WriteJSON(message{JSONRPC: "2.0", ID: m.ID, Result: map[string]any{"method": m.Method}})
	}
	id := str(m.Params, "callID")
	switch {
	case m.Method == "verto.invite" && g.call == nil:
		g.call = &call{id: id, number: str(m.Params, "caller_id_number"), sdp: str(m.Params, "sdp")}
		log.Print("incoming call")
		g.tell("incoming", map[string]any{"id": id, "number": g.call.number, "name": str(m.Params, "caller_id_name")})
	case m.Method == "verto.bye" && g.call != nil && g.call.id == id:
		g.end(str(m.Params, "cause"))
	default:
		log.Print("provider: ", m.Method)
	}
}

func (g *gateway) end(cause string) {
	if g.call == nil {
		return
	}
	log.Print("call ended: ", cause)
	g.tell("ended", map[string]any{"id": g.call.id, "cause": cause})
	g.call = nil
}

type request struct{ Username, ID, SDP, Device string }

func main() {
	cfgPath := flag.String("config", "config.toml", "whatc configuration with the database and the encryption key")
	listen := flag.String("listen", "127.0.0.1:8101", "address of the test page")
	out := flag.String("out", "results.jsonl", "where the measurements are appended")
	fake := flag.Bool("fake", false, "use a simulated provider instead of the registered one")
	flag.Parse()

	g := &gateway{status: "offline", devices: map[chan string]bool{}}
	load := accountsFrom(*cfgPath)
	mux := http.NewServeMux()
	if *fake {
		load = startFake(mux, *listen)
	}

	post := func(path string, h func(request) (int, error)) {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			var q request
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&q) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if code, err := h(q); err != nil {
				log.Print(path, ": ", err)
				http.Error(w, err.Error(), code)
			}
		})
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /extensions", func(w http.ResponseWriter, _ *http.Request) {
		accs, err := load()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		names := []string{}
		for _, a := range accs {
			names = append(names, a.username)
		}
		_ = json.NewEncoder(w).Encode(names)
	})
	mux.HandleFunc("GET /events", g.events)
	mux.HandleFunc("GET /offer", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.call == nil || g.call.id != r.FormValue("id") {
			http.Error(w, "the call is over", http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sdp": g.call.sdp})
	})
	post("/connect", func(q request) (int, error) {
		accs, err := load()
		if err != nil {
			return http.StatusInternalServerError, err
		}
		for _, a := range accs {
			if a.username == q.Username {
				return http.StatusBadGateway, g.connect(a)
			}
		}
		return http.StatusNotFound, errors.New("unknown extension")
	})
	post("/disconnect", func(request) (int, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.ws != nil {
			_ = g.ws.Close()
		}
		return 0, nil
	})
	post("/answer", func(q request) (int, error) {
		g.mu.Lock()
		if g.call == nil || g.call.id != q.ID {
			g.mu.Unlock()
			return http.StatusNotFound, errors.New("the call is over")
		}
		if g.call.device != "" || q.Device == "" {
			g.mu.Unlock()
			return http.StatusConflict, errors.New("already answered on another device")
		}
		g.call.device = q.Device
		done := g.dialog("verto.answer", g.call, map[string]any{"sdp": q.SDP})
		g.tell("answered", map[string]any{"id": q.ID, "device": q.Device})
		g.mu.Unlock()
		return http.StatusBadGateway, wait(done)
	})
	post("/hangup", func(q request) (int, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.call == nil || g.call.id != q.ID {
			return 0, nil
		}
		cause, code := "CALL_REJECTED", 21
		if g.call.device != "" {
			if g.call.device != q.Device { // a device that lost the race must not end the call
				return http.StatusConflict, errors.New("answered on another device")
			}
			cause, code = "NORMAL_CLEARING", 16
		}
		g.dialog("verto.bye", g.call, map[string]any{"cause": cause, "causeCode": code})
		g.end(cause)
		return 0, nil
	})
	mux.HandleFunc("POST /report", func(w http.ResponseWriter, r *http.Request) {
		var v map[string]any
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&v) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		v["at"], v["fake"] = time.Now().Format(time.RFC3339), *fake
		b, _ := json.Marshal(v)
		f, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			_, err = f.Write(append(b, '\n'))
			_ = f.Close()
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})

	log.Print("test page: http://", strings.Replace(*listen, "127.0.0.1", "localhost", 1))
	log.Fatal(http.ListenAndServe(*listen, localOnly(mux)))
}

// localOnly keeps other sites open in the browser from driving the extension.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := strings.Cut(r.Host, ":")
		origin := r.Header.Get("Origin")
		if (host != "localhost" && host != "127.0.0.1") || (origin != "" && origin != "http://"+r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *gateway) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	d := make(chan string, 16)
	g.mu.Lock()
	g.devices[d] = true
	d <- fmt.Sprintf("event: status\ndata: {\"status\":%q}\n\n", g.status)
	g.mu.Unlock()
	defer func() { g.mu.Lock(); delete(g.devices, d); g.mu.Unlock() }()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-d:
			_, _ = w.Write([]byte(e))
			w.(http.Flusher).Flush()
		}
	}
}

// accountsFrom reads the extensions already registered in the app.
func accountsFrom(path string) func() ([]account, error) {
	return func() ([]account, error) {
		cfg, err := config.Load(path)
		if err != nil {
			return nil, err
		}
		db, err := database.NewPostgres(&cfg.Database, false)
		if err != nil {
			return nil, err
		}
		if sql, err := db.DB(); err == nil {
			defer sql.Close() //nolint:errcheck
		}
		var exts []models.SIPExtension
		if err := db.Where("enabled AND password <> ''").Find(&exts).Error; err != nil {
			return nil, err
		}
		var accs []account
		for _, e := range exts {
			var org models.Organization
			if err := db.First(&org, "id = ?", e.OrganizationID).Error; err != nil {
				return nil, err
			}
			password, err := crypto.Decrypt(e.Password, cfg.App.EncryptionKey)
			if err != nil || crypto.IsEncrypted(password) {
				return nil, errors.New("the password could not be decrypted")
			}
			wss, _ := org.Settings["sip_wss_url"].(string)
			domain, _ := org.Settings["sip_domain"].(string)
			if strings.HasPrefix(wss, "wss://") {
				accs = append(accs, account{wss, domain, e.Username, password})
			}
		}
		return accs, nil
	}
}
