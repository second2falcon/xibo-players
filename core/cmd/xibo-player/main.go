// Command xibo-player runs the shared player core as a daemon (Raspberry Pi / Linux).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/second2falcon/xibo-players/core"
)

func main() {
	cfgPath := flag.String("config", "/etc/xibo-player/config.json", "JSON config (libraryDir, displayName, optional cmsUrl+cmsKey, ...)")
	webDir := flag.String("web-dir", "", "directory served at / (overrides webDir)")
	port := flag.Int("port", 0, "local HTTP port on 127.0.0.1 (overrides port, default 9696)")
	fault := flag.String("fault", "", `record a fault "code:reason" for the running player to report, then exit (for systemd OnFailure)`)
	flag.Parse()

	b, err := os.ReadFile(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	var cfg core.Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		log.Fatalf("%s: %v", *cfgPath, err)
	}
	if *webDir != "" {
		cfg.WebDir = *webDir
	}
	if *port != 0 {
		cfg.Port = *port
	}

	if *fault != "" {
		code, reason, _ := strings.Cut(*fault, ":")
		n, err := strconv.Atoi(code)
		if err != nil {
			log.Fatalf("-fault wants code:reason, got %q", *fault)
		}
		if err := core.AddFault(cfg.LibraryDir, n, reason); err != nil {
			log.Fatal(err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	p := &core.Player{Cfg: cfg}
	if err := p.Run(ctx); err != nil {
		log.Fatal(err)
	}
}
