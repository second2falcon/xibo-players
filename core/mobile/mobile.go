// Package mobile is the gomobile-bindable face of the core (gomobile bind -target=android).
// Only gomobile-safe types: string, int, []byte, error and interfaces.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"sync"

	"github.com/second2falcon/xibo-players/core"
)

// Listener is implemented on the Android side. Calls come from Go threads.
type Listener interface {
	OnLayouts(json string)            // {"loop":[...],"unique":[...],"overlays":[...]}
	OnXmr(action string, json string) // raw XMR message
	OnStatus(json string)
	OnPower(json string) // {"on":bool,"reason":string}: sleep or wake the device (and the TV over CEC)
	OnLog(line string)   // core log lines; Go's stderr does not reach logcat from a bound library
}

type logWriter struct{ l Listener }

func (w logWriter) Write(b []byte) (int, error) {
	w.l.OnLog(strings.TrimRight(string(b), "\n"))
	return len(b), nil
}

var (
	mu     sync.Mutex
	player *core.Player
	cancel context.CancelFunc
	done   chan struct{} // closed when Run has returned and the port is free
)

// Start runs the core in the background. cfgJSON is core.Config; libraryDir overrides its
// libraryDir. Returns once the config is accepted; later failures are logged.
func Start(cfgJSON, libraryDir string, l Listener) error {
	mu.Lock()
	defer mu.Unlock()
	if player != nil {
		return errors.New("already started")
	}
	var cfg core.Config
	if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
		return err
	}
	if libraryDir != "" {
		cfg.LibraryDir = libraryDir
	}
	p := &core.Player{Cfg: cfg, Emit: func(event, data string) {
		switch event {
		case "layouts":
			l.OnLayouts(data)
		case "status":
			l.OnStatus(data)
		case "power":
			l.OnPower(data)
		case "xmr", "control":
			var m struct{ Action string }
			json.Unmarshal([]byte(data), &m)
			if event == "control" {
				m.Action = "control"
			}
			l.OnXmr(m.Action, data)
		}
	}}
	log.SetFlags(0) // logcat adds its own timestamps
	log.SetOutput(logWriter{l})
	ctx, c := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	d := make(chan struct{})
	go func() {
		defer close(d)
		errc <- p.Run(ctx)
	}()
	select {
	case err := <-errc: // config or port error, returned straight away
		c()
		return err
	case <-p.Started():
	}
	player, cancel, done = p, c, d
	return nil
}

// Stop stops the core and returns once the HTTP port is released, so Start can follow at once.
func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	player, cancel, done = nil, nil, nil
}

func CollectNow() {
	mu.Lock()
	defer mu.Unlock()
	if player != nil {
		player.CollectNow()
	}
}

// SubmitScreenshot sends a JPEG (e.g. after OnXmr("screenShot")).
func SubmitScreenshot(jpeg []byte) error {
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return errors.New("not started")
	}
	return p.SubmitScreenshot(jpeg)
}

// ReportFault queues a fault (e.g. a crash burst seen by the watchdog) and sends it to the
// CMS now and with every collection for the next hour.
func ReportFault(code int, reason string) error {
	mu.Lock()
	p := player
	mu.Unlock()
	if p == nil {
		return errors.New("not started")
	}
	return p.ReportFault(code, reason)
}
