package core

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// TV power. The core decides whether the screen (and, over HDMI-CEC, the TV) should be on and
// emits "power" {"on":bool,"reason":string} when that changes; the platform does the switching.
//
// Inputs, latest wins:
//   - operatingHours setting: {"start":"07:00","end":"19:00","exceptions":[{"day":"Sun","start":"00:00","end":"00:00"}]}.
//     The CMS sends it for the display profile's Operating Hours day part (needs the small CMS patch;
//     a stock CMS only sends dayPartId). start == end means closed that day; end < start runs overnight.
//   - commands whose command string is "tv|on" or "tv|off": scheduled (<command> in the Schedule)
//     or sent now from the CMS (XMR commandAction). The command code can be anything.
//
// A command holds until operating hours next open or close; without operating hours it holds until
// the next command. State lives in libraryDir/.power.json so a reboot keeps a scheduled "off".

type operatingHours struct {
	Start, End string
	Exceptions []struct{ Day, Start, End string }
}

func parseHours(s string) *operatingHours {
	var h operatingHours
	if s == "" || json.Unmarshal([]byte(s), &h) != nil || h.Start == "" || h.End == "" {
		return nil
	}
	return &h
}

func minutes(hhmm string) int {
	var h, m int
	fmt.Sscanf(hhmm, "%d:%d", &h, &m)
	return h*60 + m
}

func (h *operatingHours) open(t time.Time) bool {
	start, end := h.Start, h.End
	for _, e := range h.Exceptions {
		if strings.EqualFold(e.Day, t.Format("Mon")) {
			start, end = e.Start, e.End
		}
	}
	now, s, e := t.Hour()*60+t.Minute(), minutes(start), minutes(end)
	switch {
	case s < e:
		return now >= s && now < e
	case s > e:
		return now >= s || now < e
	}
	return false
}

// tvCommand recognises "tv|on" / "tv|off" command strings.
func tvCommand(s string) (on, ok bool) {
	switch strings.ToLower(strings.ReplaceAll(s, " ", "")) {
	case "tv|on":
		return true, true
	case "tv|off":
		return false, true
	}
	return false, false
}

type powerOverride struct {
	On     bool   `json:"on"`
	Hours  *bool  `json:"hours"` // operating-hours state when it was set; it ends when that changes
	Reason string `json:"reason"`
}

type powerFile struct {
	Override *powerOverride    `json:"override"`
	Hours    string            `json:"hours"`    // last operatingHours setting, for a boot without the CMS
	Commands map[string]string `json:"commands"` // last command codes -> strings, same reason
	Tick     time.Time         `json:"tick"`     // scheduled commands up to here have been applied
}

// updatePower re-evaluates the power state at now. cmd, if set, is a command run right now.
func (p *Player) updatePower(now time.Time, cmd *bool, reason string) {
	path := filepath.Join(p.Cfg.LibraryDir, ".power.json")
	p.mu.Lock()
	if p.power == nil {
		p.power = &powerFile{Tick: now}
		if b, err := os.ReadFile(path); err == nil {
			json.Unmarshal(b, p.power)
		}
	}
	st := p.power
	if p.reg != nil && p.reg.Status == 0 {
		st.Hours, st.Commands = p.reg.Settings["operatingHours"], p.reg.Commands
	}
	hours := parseHours(st.Hours)
	var open *bool
	if hours != nil {
		o := hours.open(now)
		open = &o
	}

	// Scheduled commands due since the last tick; the latest one wins. Without a schedule yet
	// (just booted) keep the tick, so a command missed while rebooting still runs.
	if p.schedule != nil {
		var last time.Time
		for _, c := range p.schedule.Commands {
			if on, ok := tvCommand(st.Commands[c.Code]); ok && c.At.After(st.Tick) && !c.At.After(now) && !c.At.Before(last) {
				last = c.At
				st.Override = &powerOverride{on, open, "scheduled command " + c.Code}
			}
		}
		st.Tick = now
	}
	if cmd != nil { // run right now, so it beats scheduled ones
		st.Override = &powerOverride{*cmd, open, reason}
	}
	if o := st.Override; o != nil && !sameBool(o.Hours, open) {
		st.Override = nil
	}

	on, why := true, "default"
	if st.Override != nil {
		on, why = st.Override.On, st.Override.Reason
	} else if open != nil {
		on, why = *open, "operating hours"
	}
	changed := p.powerOn == nil || *p.powerOn != on
	p.powerOn = &on
	b, _ := json.Marshal(map[string]any{"on": on, "reason": why})
	p.lastPower = string(b)
	saved, _ := json.Marshal(st)
	// ponytail: written every minute (~100 bytes); write only on change if flash wear ever matters.
	writeAtomic(path, saved)
	p.mu.Unlock()

	if changed {
		log.Printf("power: %s", b)
		p.Emit("power", string(b))
	}
}

// runCommand runs a CMS command by code (XMR commandAction). Only TV power commands are known.
func (p *Player) runCommand(code string) {
	p.mu.Lock()
	s := ""
	if p.reg != nil {
		s = p.reg.Commands[code]
	} else if p.power != nil {
		s = p.power.Commands[code]
	}
	p.mu.Unlock()
	if on, ok := tvCommand(s); ok {
		p.updatePower(time.Now(), &on, "command "+code)
		return
	}
	log.Printf("command %q (%q) is not supported", code, s)
}

func sameBool(a, b *bool) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// LastPower returns the last "power" JSON (for late subscribers).
func (p *Player) LastPower() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastPower
}
