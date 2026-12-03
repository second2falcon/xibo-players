package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Fault is one entry of ReportFaults, in the shape the CMS reads (Soap6::reportFaults).
type Fault struct {
	Code    int    `json:"code"`
	Reason  string `json:"reason"`
	Date    string `json:"date"`    // when it happened
	Expires string `json:"expires"` // when the CMS should stop showing it
}

const faultTTL = time.Hour

// Faults live in libraryDir/.faults.json so they survive a crash/restart and so another
// process (the Pi's systemd OnFailure hook running `xibo-player -fault`) can add one.
// ponytail: no file locking; a fault added in the same instant as a collection can be lost.
func faultsPath(libraryDir string) string { return filepath.Join(libraryDir, ".faults.json") }

// AddFault records a fault for the next ReportFaults call (and keeps it for an hour).
func AddFault(libraryDir string, code int, reason string) error {
	if len(reason) > 255 {
		reason = reason[:255] // the CMS truncates anyway
	}
	now := time.Now()
	fs := append(activeFaults(libraryDir, now), Fault{code, reason,
		now.Format(cmsTime), now.Add(faultTTL).Format(cmsTime)})
	b, _ := json.Marshal(fs)
	return writeAtomic(faultsPath(libraryDir), b)
}

func activeFaults(libraryDir string, now time.Time) []Fault {
	var all, out []Fault
	if b, err := os.ReadFile(faultsPath(libraryDir)); err == nil {
		json.Unmarshal(b, &all)
	}
	for _, f := range all {
		if exp, err := time.ParseInLocation(cmsTime, f.Expires, time.Local); err == nil && now.Before(exp) {
			out = append(out, f)
		}
	}
	return out
}

// ReportFault records a fault and sends the current list to the CMS straight away.
func (p *Player) ReportFault(code int, reason string) error {
	if err := AddFault(p.Cfg.LibraryDir, code, reason); err != nil {
		return err
	}
	go p.sendFaults(context.Background())
	return nil
}

// sendFaults sends the full active list; the CMS replaces the display's faults with it,
// so an empty list clears faults that have expired.
func (p *Player) sendFaults(ctx context.Context) error {
	if p.xmds == nil {
		return nil
	}
	fs := activeFaults(p.Cfg.LibraryDir, time.Now())
	if fs == nil {
		fs = []Fault{}
	}
	b, _ := json.Marshal(fs)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err := p.xmds.Call(ctx, "ReportFaults", str("fault", string(b)))
	return err
}
