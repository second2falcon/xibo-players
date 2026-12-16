package core

import (
	"encoding/xml"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// Schedule is the parsed Schedule XML. Only what the v1 evaluator needs.
type Schedule struct {
	Default  int
	Layouts  []ScheduledLayout
	Overlays []ScheduledLayout
	Commands []ScheduledCommand
}

// ScheduledCommand is a <command> event: run the command with this code at At.
type ScheduledCommand struct {
	At   time.Time
	Code string
}

type ScheduledLayout struct {
	File         int
	From, To     time.Time // To is zero when open-ended
	ScheduleID   int
	Priority     int
	ShareOfVoice int
	Duration     int
	IsOverlay    bool
	Attrs        map[string]string // every attribute, passed to XLR as response.$
	HasCriteria  bool
}

const cmsTime = "2006-01-02 15:04:05"

// ParseSchedule parses the ScheduleXml. Dates are in the display's local time; like electron
// (new Date("Y-m-d H:i:s")) we read them in the device's time zone.
// GUESS: the device's zone matches the display's zone in the CMS.
func ParseSchedule(s string) (*Schedule, error) {
	type node struct {
		Attrs    []xml.Attr `xml:",any,attr"`
		Criteria []struct{} `xml:"criteria"`
	}
	var doc struct {
		Default struct {
			File int `xml:"file,attr"`
		} `xml:"default"`
		Layouts  []node `xml:"layout"`
		Overlays []node `xml:"overlays>overlay"`
		Commands []struct {
			Date     string     `xml:"date,attr"`
			Code     string     `xml:"code,attr"`
			Criteria []struct{} `xml:"criteria"`
		} `xml:"command"`
	}
	if err := xml.Unmarshal([]byte(s), &doc); err != nil {
		return nil, fmt.Errorf("Schedule: %w", err)
	}
	conv := func(n node, overlay bool) ScheduledLayout {
		a := map[string]string{}
		for _, at := range n.Attrs {
			a[at.Name.Local] = at.Value
		}
		atoi := func(k string) int { v, _ := strconv.Atoi(a[k]); return v }
		l := ScheduledLayout{File: atoi("file"), ScheduleID: atoi("scheduleid"), Priority: atoi("priority"),
			ShareOfVoice: atoi("shareOfVoice"), Duration: atoi("duration"), IsOverlay: overlay, Attrs: a,
			HasCriteria: len(n.Criteria) > 0}
		l.From, _ = time.ParseInLocation(cmsTime, a["fromdt"], time.Local)
		l.To, _ = time.ParseInLocation(cmsTime, a["todt"], time.Local)
		return l
	}
	out := &Schedule{Default: doc.Default.File}
	for _, n := range doc.Layouts {
		out.Layouts = append(out.Layouts, conv(n, false))
	}
	for _, n := range doc.Overlays {
		out.Overlays = append(out.Overlays, conv(n, true))
	}
	for _, c := range doc.Commands {
		at, err := time.ParseInLocation(cmsTime, c.Date, time.Local)
		if err == nil && len(c.Criteria) == 0 { // criteria are not evaluated, like layouts
			out.Commands = append(out.Commands, ScheduledCommand{at, c.Code})
		}
	}
	return out, nil
}

func (l ScheduledLayout) activeAt(t time.Time) bool {
	return !t.Before(l.From) && (l.To.IsZero() || t.Before(l.To))
}

// Current returns the layouts to loop and the overlays to show at t.
// v1 rules: active window, highest priority wins, default layout as fallback.
// ponytail: criteria, shareOfVoice interrupts, maxPlaysPerHour, geo and sync events are not
// evaluated (events with criteria are skipped). Port electron's scheduleManager.ts when needed.
func (s *Schedule) Current(t time.Time, playable func(layoutID int) bool) (loop, overlays []ScheduledLayout) {
	best := -1 << 31
	for _, l := range s.Layouts {
		if !l.activeAt(t) || l.HasCriteria || !playable(l.File) {
			continue
		}
		if l.Priority > best {
			best, loop = l.Priority, nil
		}
		if l.Priority == best {
			loop = append(loop, l)
		}
	}
	sort.SliceStable(loop, func(i, j int) bool { return loop[i].ScheduleID < loop[j].ScheduleID })
	if len(loop) == 0 && s.Default != 0 && playable(s.Default) {
		loop = []ScheduledLayout{{File: s.Default, ScheduleID: -1, Attrs: map[string]string{"file": strconv.Itoa(s.Default)}}}
	}
	for _, o := range s.Overlays {
		if o.activeAt(t) && !o.HasCriteria && playable(o.File) {
			overlays = append(overlays, o)
		}
	}
	return loop, overlays
}
