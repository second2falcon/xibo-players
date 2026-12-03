// Package mobile is the gomobile-bindable face of the core (gomobile bind -target=android).
// Only gomobile-safe types: string, int, []byte, error and interfaces.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/second2falcon/xibo-players/core"
)

// Listener is implemented on the Android side. Calls come from Go threads.
type Listener interface {
	OnLayouts(json string)            // {"loop":[...],"unique":[...],"overlays":[...]}
	OnXmr(action string, json string) // raw XMR message
	OnStatus(json string)
}

var (
	mu     sync.Mutex
	player *core.Player
	cancel context.CancelFunc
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
		case "xmr", "control":
			var m struct{ Action string }
			json.Unmarshal([]byte(data), &m)
			if event == "control" {
				m.Action = "control"
			}
			l.OnXmr(m.Action, data)
		}
	}}
	ctx, c := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- p.Run(ctx) }()
	select {
	case err := <-errc: // config or port error, returned straight away
		c()
		return err
	case <-p.Started():
	}
	player, cancel = p, c
	return nil
}

func Stop() {
	mu.Lock()
	defer mu.Unlock()
	if cancel != nil {
		cancel()
	}
	player, cancel = nil, nil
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
