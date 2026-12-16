package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"
)

// Xibo's hosted activation service, the same one the official players use (electron-player
// ConfigHandler.ts, android ConfigActivity.kt). Variables so tests can point them elsewhere.
var (
	activationURL  = "https://auth.signlicence.co.uk"
	activationPoll = 12500 * time.Millisecond // electron's interval
)

// activate gets the CMS address and key with a display code: the player shows a code, the
// CMS operator enters it in Displays > Add Display, the CMS posts its address and key to the
// service and we pick them up. The key comes back as "key||code" so the CMS can apply the
// Add Display settings on first registration; the CMS accepts it like that on every call.
// The code is shown through "status" events (code ACTIVATION). Returns only on success or
// when ctx is done.
func (p *Player) activate(ctx context.Context) (cmsURL, cmsKey string, err error) {
	hc := &http.Client{Timeout: 10 * time.Second}
	call := func(method, u string, body, out any) error {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := hc.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			return fmt.Errorf("HTTP %d from %s", res.StatusCode, req.URL.Path)
		}
		return json.NewDecoder(res.Body).Decode(out)
	}
	wait := func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(activationPoll):
			return true
		}
	}

	for {
		var gen struct {
			UserCode   string `json:"user_code"`
			DeviceCode string `json:"device_code"`
		}
		err := call("POST", activationURL+"/generateCode", map[string]string{
			"hardwareId": p.Cfg.HardwareKey, "type": p.Cfg.ClientType, "version": p.Cfg.ClientVersion,
		}, &gen)
		if err == nil && gen.UserCode == "" {
			err = fmt.Errorf("no user_code from %s", activationURL)
		}
		if err == nil {
			log.Printf("activate: code %s", gen.UserCode)
			p.emitStatus("ACTIVATION", "Display code: "+gen.UserCode+
				"\nIn the CMS go to Displays > Add Display and enter this code.")
			q := url.Values{"user_code": {gen.UserCode}, "device_code": {gen.DeviceCode}}
			for wait() {
				var d struct {
					Message    string `json:"message"`
					CMSAddress string `json:"cmsAddress"`
					CMSKey     string `json:"cmsKey"`
				}
				if err = call("GET", activationURL+"/getDetails?"+q.Encode(), nil, &d); err != nil {
					break // expired code: get a fresh one
				}
				if d.Message != "" || d.CMSAddress == "" || d.CMSKey == "" {
					continue // not claimed yet
				}
				log.Printf("activate: claimed by %s", d.CMSAddress)
				return d.CMSAddress, d.CMSKey, nil
			}
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		log.Printf("activate: %v", err)
		p.emitStatus("ACTIVATION", "Display code unavailable (no internet?), retrying...")
		if !wait() {
			return "", "", ctx.Err()
		}
	}
}
