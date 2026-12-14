//go:build spike

package main

import (
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/google/uuid"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// startFake is a provider with real WebRTC media: POST /fake/call rings the extension, sends
// PCMU audio and hangs up 6 s after the first packet that comes back.
func startFake(mux *http.ServeMux, listen string) func() ([]account, error) {
	var mu sync.Mutex
	var ws *websocket.Conn
	var pc *webrtc.PeerConnection
	write := func(m message) {
		mu.Lock()
		defer mu.Unlock()
		m.JSONRPC = "2.0"
		if ws != nil {
			_ = ws.WriteJSON(m)
		}
	}
	mux.HandleFunc("GET /fake/verto", func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		mu.Lock()
		ws = c
		mu.Unlock()
		for {
			var m message
			if c.ReadJSON(&m) != nil {
				return
			}
			if m.Method == "" {
				continue
			}
			write(message{ID: m.ID, Result: map[string]any{"message": "ok"}})
			if m.Method == "verto.answer" {
				if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: str(m.Params, "sdp")}); err != nil {
					log.Print("fake: ", err)
				}
			}
			if m.Method == "verto.bye" && pc != nil {
				_ = pc.Close()
			}
		}
	})
	mux.HandleFunc("POST /fake/call", func(w http.ResponseWriter, _ *http.Request) {
		id := uuid.NewString()
		p, err := webrtc.NewPeerConnection(webrtc.Configuration{})
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		pc = p
		track, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU}, "a", "a")
		_, _ = p.AddTrack(track)
		var got atomic.Int64
		p.OnTrack(func(t *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
			time.AfterFunc(6*time.Second, func() {
				log.Print("fake: packets received from the device: ", got.Load())
				write(message{ID: 9001, Method: "verto.bye", Params: map[string]any{"callID": id, "cause": "NORMAL_CLEARING"}})
				_ = p.Close()
			})
			for {
				if _, _, err := t.ReadRTP(); err != nil {
					return
				}
				got.Add(1)
			}
		})
		go func() { // a 400 Hz square wave
			frame := make([]byte, 160)
			for i := range frame {
				frame[i] = []byte{0x90, 0x10}[i/10%2]
			}
			for range time.Tick(20 * time.Millisecond) {
				if p.ConnectionState() == webrtc.PeerConnectionStateClosed || track.WriteSample(media.Sample{Data: frame, Duration: 20 * time.Millisecond}) != nil {
					return
				}
			}
		}()
		offer, _ := p.CreateOffer(nil)
		ready := webrtc.GatheringCompletePromise(p)
		_ = p.SetLocalDescription(offer)
		<-ready
		write(message{ID: 9000, Method: "verto.invite", Params: map[string]any{"callID": id, "sdp": p.LocalDescription().SDP, "caller_id_number": "9652", "caller_id_name": "Simulado"}})
	})
	return func() ([]account, error) {
		return []account{{"ws://" + listen + "/fake/verto", "fake.test", "1000", "fake"}}, nil
	}
}
