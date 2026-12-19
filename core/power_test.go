package core

import (
	"testing"
	"time"
)

func TestPower(t *testing.T) {
	day := func(hhmm string) time.Time { // a Wednesday
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-16 "+hhmm, time.Local)
		return tm
	}
	var got []string
	dir := t.TempDir()
	newPlayer := func() *Player {
		p := &Player{Cfg: Config{LibraryDir: dir}, Emit: func(e, d string) { got = append(got, d) }}
		p.reg = &Registration{Settings: map[string]string{
			"operatingHours": `{"start":"07:00","end":"19:00","exceptions":[{"day":"Sun","start":"00:00","end":"00:00"}]}`},
			Commands: map[string]string{"TVOFF": "tv|off", "TVON": "TV|On", "REBOOT": "reboot"}}
		return p
	}
	p := newPlayer()
	check := func(at, want string) {
		t.Helper()
		p.updatePower(day(at), nil, "")
		if p.lastPower != want {
			t.Fatalf("%s: got %s, want %s", at, p.lastPower, want)
		}
	}
	check("06:59", `{"on":false,"reason":"operating hours"}`)
	check("07:00", `{"on":true,"reason":"operating hours"}`)

	// A scheduled off holds until operating hours change, and survives a restart.
	p.schedule = &Schedule{Commands: []ScheduledCommand{{day("12:00"), "TVOFF"}, {day("12:00"), "REBOOT"}}}
	check("11:59", `{"on":true,"reason":"operating hours"}`)
	check("12:00", `{"on":false,"reason":"scheduled command TVOFF"}`)
	p = &Player{Cfg: Config{LibraryDir: dir}, Emit: p.Emit} // offline reboot: no registration, saved state only
	check("13:00", `{"on":false,"reason":"scheduled command TVOFF"}`)
	check("19:00", `{"on":false,"reason":"operating hours"}`)

	// A command sent now turns it on until hours change again (next morning they're open anyway).
	on := true
	p.updatePower(day("20:00"), &on, "command TVON")
	check("23:00", `{"on":true,"reason":"command TVON"}`)
	if n := len(got); n != 5 { // only changes are emitted, plus the first state of each player
		t.Fatalf("emitted %d: %v", n, got)
	}

	// Exceptions and overnight hours.
	h := parseHours(`{"start":"18:00","end":"02:00","exceptions":[{"day":"Wed","start":"00:00","end":"00:00"}]}`)
	if h.open(day("20:00")) || !h.open(day("20:00").AddDate(0, 0, 1)) || !h.open(day("01:00").AddDate(0, 0, 1)) {
		t.Fatal("exceptions/overnight wrong")
	}
}

func TestParseCommands(t *testing.T) {
	r, err := parseRegistration(`<display status="0" code="READY"><collectInterval>60</collectInterval><commands><TVOFF><commandString><![CDATA[tv|off]]></commandString><validationString><![CDATA[]]></validationString></TVOFF></commands></display>`)
	if err != nil || r.Commands["TVOFF"] != "tv|off" || r.Settings["collectInterval"] != "60" {
		t.Fatal(err, r)
	}
	s, err := ParseSchedule(`<schedule><default file="1"/><command date="2026-12-16 19:00:00" scheduleid="5" code="TVOFF"/></schedule>`)
	if err != nil || len(s.Commands) != 1 || s.Commands[0].Code != "TVOFF" || s.Commands[0].At.Hour() != 19 {
		t.Fatal(err, s)
	}
}
