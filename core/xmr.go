package core

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/websocket"
)

// XMR is the WebSocket client for the CMS's push channel (clientType linux >= 400).
// Protocol: connect, send {"type":"init","key","channel"}, then receive "H" heartbeats
// (every 30 s) and plain JSON actions {"action","createdDt","ttl",...}.
type XMR struct {
	URL, Key, Channel string
	OnAction          func(action string, raw []byte)

	connected atomic.Bool
	lastMsg   atomic.Int64 // unix seconds
}

func (x *XMR) Connected() bool { return x.connected.Load() }

// Run connects and reconnects with backoff until ctx is done.
func (x *XMR) Run(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := x.session(ctx)
		x.connected.Store(false)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = 5 * time.Second // it was up for a while, so not a crash loop
		}
		log.Printf("xmr: disconnected (%v), retry in %s", err, backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, 2*time.Minute)
	}
}

func (x *XMR) session(ctx context.Context) error {
	cfg, err := websocket.NewConfig(x.URL, originFor(x.URL))
	if err != nil {
		return err
	}
	conn, err := cfg.DialContext(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	init, _ := json.Marshal(map[string]string{"type": "init", "key": x.Key, "channel": x.Channel})
	if err := websocket.Message.Send(conn, string(init)); err != nil {
		return err
	}
	x.connected.Store(true)
	log.Printf("xmr: connected to %s", x.URL)

	for {
		// Heartbeats come every 30 s; three missed means the socket is dead.
		conn.SetReadDeadline(time.Now().Add(95 * time.Second))
		var msg []byte
		if err := websocket.Message.Receive(conn, &msg); err != nil {
			return err
		}
		x.lastMsg.Store(time.Now().Unix())
		if string(msg) == "H" {
			continue
		}
		var m struct {
			Action    string    `json:"action"`
			CreatedDt time.Time `json:"createdDt"`
			TTL       int       `json:"ttl"`
		}
		if err := json.Unmarshal(msg, &m); err != nil || m.Action == "" {
			log.Printf("xmr: ignoring message %q", msg)
			continue
		}
		if m.TTL > 0 && !m.CreatedDt.IsZero() && time.Now().After(m.CreatedDt.Add(time.Duration(m.TTL)*time.Second)) {
			log.Printf("xmr: dropping expired %s", m.Action)
			continue
		}
		if x.OnAction != nil {
			x.OnAction(m.Action, msg)
		}
	}
}

// originFor turns ws(s)://host/xmr into http(s)://host for the Origin header.
func originFor(u string) string {
	o := strings.Replace(strings.Replace(u, "wss://", "https://", 1), "ws://", "http://", 1)
	if i := strings.Index(o[8:], "/"); i >= 0 {
		o = o[:8+i]
	}
	return o
}

// xmrURL picks the WebSocket address: the CMS setting if given, else {cms}/xmr.
func xmrURL(cmsURL, setting string) string {
	if setting != "" {
		return setting
	}
	u := strings.Replace(strings.Replace(cmsURL, "https://", "wss://", 1), "http://", "ws://", 1)
	return strings.TrimRight(u, "/") + "/xmr"
}
