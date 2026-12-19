// Package core is the shared Xibo player core: XMDS collection loop, downloads, schedule,
// WebSocket XMR and a local HTTP server that XLR (in a browser or WebView) reads from.
package core

import (
	"archive/zip"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config is the player's JSON config. Only libraryDir is required: without cmsUrl and cmsKey
// the core gets them with a display (activation) code, see activate.go.
type Config struct {
	CMSURL        string `json:"cmsUrl"`
	CMSKey        string `json:"cmsKey"`
	DisplayName   string `json:"displayName"`
	LibraryDir    string `json:"libraryDir"`
	HardwareKey   string `json:"hardwareKey,omitempty"` // generated and kept in libraryDir/.identity.json if empty
	XMRChannel    string `json:"xmrChannel,omitempty"`  // same
	Port          int    `json:"port,omitempty"`        // local HTTP server, default 9696, bound to 127.0.0.1
	WebDir        string `json:"webDir,omitempty"`      // served at / (the XLR host page)
	ClientType    string `json:"clientType,omitempty"`  // default linux (Pi); the Android app uses android
	ClientCode    int    `json:"clientCode,omitempty"`  // default 400 (WebSocket XMR needs linux >= 400, android >= 408)
	ClientVersion string `json:"clientVersion,omitempty"`
	LicenceResult string `json:"licenceResult,omitempty"` // reported to the CMS for non-linux types (Android sends "OSS")
}

const (
	defaultClientCode = 400
	defaultVersion    = "0.1.0"
)

// Player runs the whole core. Emit receives every event as (name, JSON):
//
//	"layouts" {"loop":[...],"unique":[...],"overlays":[...]}  XLR input, electron InputLayoutType items
//	"xmr"     the raw XMR message (has "action")               actions the platform must handle
//	"status"  {"code","message","filesDone","filesTotal","xmrConnected","lastCollection","rotation"}
//	"power"   {"on":bool,"reason":string}                     switch the screen/TV (see power.go)
type Player struct {
	Cfg  Config
	Emit func(event, data string)

	xmds *XMDS

	mu         sync.Mutex
	reg        *Registration
	files      []RequiredFile
	done       map[string]bool // LocalName -> downloaded and verified
	schedule   *Schedule
	lastLayout string // last "layouts" JSON emitted
	checkRF    string
	checkSched string
	xmr        *XMR
	xmrCancel  context.CancelFunc
	md5Cache   map[string]string // "name|size|mtime" -> md5
	power      *powerFile        // see power.go
	powerOn    *bool             // last emitted
	lastPower  string
	lastStatus string // last "status" JSON emitted
	id         identity

	collectCh chan struct{}
	startOnce sync.Once
	started   chan struct{}
}

// Started is closed once the HTTP server is listening.
func (p *Player) Started() <-chan struct{} {
	p.startOnce.Do(func() { p.started = make(chan struct{}) })
	return p.started
}

// Run validates the config, starts the HTTP server and runs the loop until ctx is done.
func (p *Player) Run(ctx context.Context) error {
	c := &p.Cfg
	if c.LibraryDir == "" {
		return errors.New("config needs libraryDir")
	}
	if c.Port == 0 {
		c.Port = 9696
	}
	if c.ClientType == "" {
		c.ClientType = "linux"
	}
	if c.ClientCode == 0 {
		c.ClientCode = defaultClientCode
	}
	if c.ClientVersion == "" {
		c.ClientVersion = defaultVersion
	}
	if c.DisplayName == "" {
		c.DisplayName, _ = os.Hostname()
	}
	if err := os.MkdirAll(c.LibraryDir, 0o755); err != nil {
		return err
	}
	if err := p.loadIdentity(); err != nil {
		return err
	}
	if p.Emit == nil {
		p.Emit = func(string, string) {}
	}
	p.done = map[string]bool{}
	p.md5Cache = map[string]string{}
	p.collectCh = make(chan struct{}, 1)
	p.loadLastSchedule()

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: p.Handler()}
	go srv.Serve(ln)
	defer srv.Close()
	p.Started()
	close(p.started)
	log.Printf("player: hardwareKey %s, xmrChannel %s, serving on %s", c.HardwareKey, c.XMRChannel, ln.Addr())

	p.emitLayouts()                    // last saved schedule, or splash until the first one arrives
	p.updatePower(time.Now(), nil, "") // saved state, so a reboot at night keeps the TV off
	if c.CMSURL == "" || c.CMSKey == "" {
		url, key, err := p.activate(ctx)
		if err != nil {
			return nil // ctx done
		}
		p.mu.Lock()
		c.CMSURL, c.CMSKey = url, key
		p.mu.Unlock()
		p.emitStatus("CONNECTING", "Connecting to "+url)
		p.id.CMSURL, p.id.CMSKey = url, key
		if err := p.saveIdentity(); err != nil {
			return err
		}
	}
	p.mu.Lock()
	c.CMSURL = strings.TrimRight(c.CMSURL, "/")
	p.mu.Unlock()
	p.xmds = &XMDS{CMSURL: c.CMSURL, ServerKey: c.CMSKey, HardwareKey: c.HardwareKey,
		HTTP: &http.Client{Timeout: 10 * time.Minute}}
	interval := 5 * time.Minute
	tick := time.NewTicker(time.Minute) // schedule re-evaluation
	defer tick.Stop()
	next := time.Now()
	for {
		if !time.Now().Before(next) {
			p.collect(ctx)
			interval = time.Duration(p.setting("collectInterval", 300)) * time.Second
			if !p.ready() {
				interval = 30 * time.Second // pick up authorisation (or a CMS coming back) quickly
			}
			next = time.Now().Add(interval)
		}
		select {
		case <-ctx.Done():
			p.stopXMR()
			return nil
		case <-p.collectCh:
			next = time.Now()
		case <-tick.C:
			p.emitLayouts()
			p.updatePower(time.Now(), nil, "")
		case <-time.After(time.Until(next)):
		}
	}
}

// CollectNow asks for a collection as soon as possible (coalesced).
func (p *Player) CollectNow() {
	select {
	case p.collectCh <- struct{}{}:
	default:
	}
}

// ready reports whether the last RegisterDisplay succeeded with status READY.
func (p *Player) ready() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reg != nil && p.reg.Status == 0
}

func (p *Player) setting(name string, def int) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reg == nil {
		return def
	}
	return p.reg.Int(name, def)
}

// identity is libraryDir/.identity.json (mode 600, never served under /files/).
type identity struct {
	HardwareKey, XMRChannel string
	// From display-code activation; only used when the config has no cmsUrl/cmsKey.
	CMSURL string `json:",omitempty"`
	CMSKey string `json:",omitempty"`
}

func (p *Player) loadIdentity() error {
	id := &p.id
	if b, err := os.ReadFile(filepath.Join(p.Cfg.LibraryDir, ".identity.json")); err == nil {
		json.Unmarshal(b, id)
	}
	if p.Cfg.HardwareKey == "" {
		if id.HardwareKey == "" {
			id.HardwareKey = randHex(20) // 40 chars, like electron's machine-id
		}
		p.Cfg.HardwareKey = id.HardwareKey
	}
	if p.Cfg.XMRChannel == "" {
		if id.XMRChannel == "" {
			id.XMRChannel = uuid()
		}
		p.Cfg.XMRChannel = id.XMRChannel
	}
	id.HardwareKey, id.XMRChannel = p.Cfg.HardwareKey, p.Cfg.XMRChannel
	if p.Cfg.CMSURL == "" || p.Cfg.CMSKey == "" {
		p.Cfg.CMSURL, p.Cfg.CMSKey = id.CMSURL, id.CMSKey
	}
	return p.saveIdentity()
}

func (p *Player) saveIdentity() error {
	b, _ := json.Marshal(p.id)
	return os.WriteFile(filepath.Join(p.Cfg.LibraryDir, ".identity.json"), b, 0o600)
}

// collect is one XMDS cycle. Minimum viable loop from the protocol map:
// RegisterDisplay -> RequiredFiles -> downloads -> MediaInventory -> Schedule -> NotifyStatus.
func (p *Player) collect(ctx context.Context) {
	c := p.Cfg
	reg, err := p.xmds.RegisterDisplay(ctx, RegisterArgs{
		DisplayName: c.DisplayName, ClientType: c.ClientType, ClientVersion: c.ClientVersion,
		ClientCode: c.ClientCode, MacAddress: macAddress(), XMRChannel: c.XMRChannel, LicenceResult: c.LicenceResult,
		OperatingSystem: fmt.Sprintf(`{"os":%q,"arch":%q}`, runtime.GOOS, runtime.GOARCH),
	})
	if err != nil {
		log.Printf("collect: register: %v", err)
		p.emitStatus("ERROR", err.Error())
		return
	}
	p.mu.Lock()
	p.reg = reg
	p.mu.Unlock()
	log.Printf("collect: register %s: %s", reg.Code, reg.Message)
	if reg.Status != 0 {
		p.emitStatus(reg.Code, reg.Message)
		return
	}

	p.ensureXMR(ctx, reg)
	if reg.Settings["screenShotRequested"] == "1" {
		p.Emit("xmr", `{"action":"screenShot"}`)
	}

	// Like electron: only re-fetch lists whose CMS checksum changed (or that failed last time).
	if reg.CheckRF == "" || reg.CheckRF != p.checkRF || p.missingFiles() {
		if err := p.syncFiles(ctx); err != nil {
			log.Printf("collect: files: %v", err)
		} else {
			p.checkRF = reg.CheckRF
		}
	}
	if reg.CheckSchedule == "" || reg.CheckSchedule != p.checkSched {
		if s, err := p.xmds.Schedule(ctx); err != nil {
			log.Printf("collect: schedule: %v", err)
		} else if sch, err := ParseSchedule(s); err != nil {
			log.Printf("collect: %v", err)
		} else {
			p.mu.Lock()
			p.schedule = sch
			p.mu.Unlock()
			p.checkSched = reg.CheckSchedule
			if err := writeAtomic(filepath.Join(p.Cfg.LibraryDir, scheduleFile), []byte(s)); err != nil {
				log.Printf("collect: save schedule: %v", err)
			}
		}
	}
	p.emitLayouts()
	p.updatePower(time.Now(), nil, "")

	if err := p.xmds.NotifyStatus(ctx, p.statusJSON()); err != nil {
		log.Printf("collect: notifyStatus: %v", err)
	}
	if err := p.sendFaults(ctx); err != nil {
		log.Printf("collect: reportFaults: %v", err)
	}
	p.emitStatus(reg.Code, reg.Message)
}

// The last schedule and file list are kept in the library (dot files are never served), so a
// restart while the CMS is unreachable keeps playing instead of showing the splash.
const scheduleFile, filesFile = ".schedule.xml", ".files.json"

// loadLastSchedule restores them. A file counts as downloaded if it is on disk: downloads are
// renamed into place only once complete. The CMS checksums stay empty, so the first
// collection that reaches the CMS refreshes both.
func (p *Player) loadLastSchedule() {
	dir := p.Cfg.LibraryDir
	if b, err := os.ReadFile(filepath.Join(dir, scheduleFile)); err == nil {
		if sch, err := ParseSchedule(string(b)); err == nil {
			p.schedule = sch
		} else {
			log.Printf("player: saved schedule: %v", err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, filesFile))
	if err != nil || json.Unmarshal(b, &p.files) != nil {
		return
	}
	for _, f := range p.files {
		if n := f.LocalName(); n != "" {
			_, err := os.Stat(filepath.Join(dir, n))
			p.done[n] = err == nil
		}
	}
	log.Printf("player: loaded last schedule (%d files)", len(p.files))
}

func (p *Player) missingFiles() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.files {
		if !p.done[f.LocalName()] {
			return true
		}
	}
	return false
}

// syncFiles fetches RequiredFiles, downloads what is missing, purges and reports inventory.
func (p *Player) syncFiles(ctx context.Context) error {
	fl, err := p.xmds.RequiredFiles(ctx)
	if err != nil {
		return err
	}
	inv := make([]InventoryItem, 0, len(fl.Files))
	done := map[string]bool{}
	// ponytail: sequential downloads; add a small pool (maxConcurrentDownloads) if big libraries are slow.
	for _, f := range fl.Files {
		name := f.LocalName()
		ok := false
		if name == "" {
			log.Printf("files: skipping %s %s with no usable name", f.Type, f.ID)
		} else if err := p.fetch(ctx, f, name); err != nil {
			log.Printf("files: %s: %v", name, err)
		} else {
			ok = true
		}
		done[name] = ok
		inv = append(inv, InventoryItem{f, ok})
	}
	for _, it := range fl.Purge {
		if n := safeName(it.StoredAs); n != "" {
			os.Remove(filepath.Join(p.Cfg.LibraryDir, n))
		}
	}
	p.mu.Lock()
	p.files, p.done = fl.Files, done
	p.mu.Unlock()
	if b, err := json.Marshal(fl.Files); err == nil {
		if err := writeAtomic(filepath.Join(p.Cfg.LibraryDir, filesFile), b); err != nil {
			log.Printf("files: save list: %v", err)
		}
	}
	return p.xmds.MediaInventory(ctx, inv)
}

// fetch makes sure one required file is in the library.
func (p *Player) fetch(ctx context.Context, f RequiredFile, name string) error {
	dst := filepath.Join(p.Cfg.LibraryDir, name)
	switch f.Type {
	case "resource":
		// Resources have no md5; we only get here when the CMS's file list changed, so refetch.
		html, err := p.xmds.GetResource(ctx, f)
		if err != nil {
			return err
		}
		return writeAtomic(dst, []byte(localizeLinks(html)))
	case "widget":
		// ponytail: data is refreshed on list changes and XMR dataUpdate only; add per-widget
		// updateInterval timers when data widgets need it.
		data, err := p.xmds.GetData(ctx, f.ID)
		if err != nil {
			return err
		}
		return writeAtomic(dst, []byte(data))
	}

	if f.MD5 != "" && p.fileMD5(dst) == f.MD5 {
		return p.extractIfPackage(name)
	}
	tmp := dst + ".part"
	defer os.Remove(tmp)
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := md5.New()
	w := io.MultiWriter(out, h)
	if f.Download == "http" {
		err = httpDownload(ctx, p.xmds.client(), f.Path, w)
	} else {
		err = p.xmdsDownload(ctx, f, w)
	}
	out.Close()
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); f.MD5 != "" && got != f.MD5 {
		return fmt.Errorf("md5 mismatch: want %s got %s", f.MD5, got)
	}
	if f.FileType == "fontCss" || strings.HasSuffix(name, ".css") {
		if b, err := os.ReadFile(tmp); err == nil {
			os.WriteFile(tmp, []byte(localizeLinks(string(b))), 0o644)
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	os.RemoveAll(filepath.Join(p.Cfg.LibraryDir, "html-package", name)) // new version: re-extract
	return p.extractIfPackage(name)
}

// extractIfPackage unpacks an HTML package (.htz) to <library>/html-package/<name>/, where
// XLR expects it (electron's htmlPackage.ts). Entries escaping that dir are skipped.
func (p *Player) extractIfPackage(name string) error {
	if !strings.HasSuffix(strings.ToLower(name), ".htz") {
		return nil
	}
	dir := filepath.Join(p.Cfg.LibraryDir, "html-package", name)
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	zr, err := zip.OpenReader(filepath.Join(p.Cfg.LibraryDir, name))
	if err != nil {
		return err
	}
	defer zr.Close()
	tmp := dir + ".part"
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	for _, zf := range zr.File {
		rel := filepath.FromSlash(strings.ReplaceAll(zf.Name, `\`, "/"))
		if !filepath.IsLocal(rel) || strings.HasSuffix(zf.Name, "/") {
			continue
		}
		out := filepath.Join(tmp, rel)
		os.MkdirAll(filepath.Dir(out), 0o755)
		r, err := zf.Open()
		if err != nil {
			return err
		}
		w, err := os.Create(out)
		if err == nil {
			_, err = io.Copy(w, r)
			w.Close()
		}
		r.Close()
		if err != nil {
			return err
		}
	}
	return os.Rename(tmp, dir)
}

func httpDownload(ctx context.Context, c *http.Client, url string, w io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

func (p *Player) xmdsDownload(ctx context.Context, f RequiredFile, w io.Writer) error {
	const chunk = 2 << 20
	if f.Type == "layout" || f.Size <= 0 {
		b, err := p.xmds.GetFile(ctx, f, 0, max(f.Size, chunk)) // layouts come whole
		if err == nil {
			_, err = w.Write(b)
		}
		return err
	}
	for off := int64(0); off < f.Size; off += chunk {
		b, err := p.xmds.GetFile(ctx, f, off, min(chunk, f.Size-off))
		if err != nil {
			return err
		}
		if len(b) == 0 {
			return errors.New("empty chunk")
		}
		w.Write(b)
	}
	return nil
}

// fileMD5 returns the md5 of a library file, cached by size+mtime so a Pi does not re-hash
// every video on each file-list change.
func (p *Player) fileMD5(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%s|%d|%d", path, st.Size(), st.ModTime().UnixNano())
	if v, ok := p.md5Cache[key]; ok {
		return v
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := md5.New()
	io.Copy(h, f)
	v := hex.EncodeToString(h.Sum(nil))
	p.md5Cache[key] = v
	return v
}

// ---- layouts for XLR ----

// layoutItem matches electron's InputLayoutType, which XLR's updateLoop takes.
type layoutItem struct {
	LayoutID     int            `json:"layoutId"`
	Path         string         `json:"path"`
	ShortPath    string         `json:"shortPath"`
	Response     map[string]any `json:"response"`
	ScheduleID   int            `json:"scheduleId"`
	ShareOfVoice int            `json:"shareOfVoice"`
	Duration     int            `json:"duration"`
	Code         string         `json:"code,omitempty"`
	IsOverlay    bool           `json:"isOverlay,omitempty"`
}

var codeRe = regexp.MustCompile(`\bcode="([^"]*)"`)

func (p *Player) emitLayouts() {
	p.mu.Lock()
	sch := p.schedule
	layoutFile := map[int]string{}
	for _, f := range p.files {
		if f.Type == "layout" && p.done[f.LocalName()] {
			id, _ := strconv.Atoi(f.ID)
			layoutFile[id] = f.LocalName()
		}
	}
	p.mu.Unlock()
	if sch == nil {
		sch = &Schedule{} // no schedule yet: emit the splash loop, as electron does
	}
	playable := func(id int) bool { _, ok := layoutFile[id]; return ok }
	item := func(l ScheduledLayout) layoutItem {
		name := layoutFile[l.File]
		it := layoutItem{LayoutID: l.File, Path: name, ShortPath: name, ScheduleID: l.ScheduleID,
			ShareOfVoice: l.ShareOfVoice, Duration: l.Duration, IsOverlay: l.IsOverlay,
			Response: map[string]any{"$": l.Attrs}} // GUESS: xml2js shape, which is what electron passes
		if b, err := os.ReadFile(filepath.Join(p.Cfg.LibraryDir, name)); err == nil {
			if m := codeRe.FindSubmatch(b[:min(len(b), 4096)]); m != nil {
				it.Code = string(m[1])
			}
		}
		return it
	}
	loop, overlays := sch.Current(time.Now(), playable)
	out := struct {
		Loop     []layoutItem `json:"loop"`
		Unique   []layoutItem `json:"unique"`
		Overlays []layoutItem `json:"overlays"`
	}{[]layoutItem{}, []layoutItem{}, []layoutItem{}}
	for _, l := range loop {
		out.Loop = append(out.Loop, item(l))
	}
	if len(out.Loop) == 0 { // splash, as electron does
		out.Loop = append(out.Loop, layoutItem{LayoutID: 0, Path: "0.xlf", ShortPath: "0.xlf", ScheduleID: -1})
	}
	for _, o := range overlays {
		out.Overlays = append(out.Overlays, item(o))
	}
	seen := map[int]bool{}
	all := append(append([]ScheduledLayout{{File: sch.Default, ScheduleID: -1, Attrs: map[string]string{}}}, sch.Layouts...), sch.Overlays...)
	for _, l := range all {
		if playable(l.File) && !seen[l.File] {
			seen[l.File] = true
			out.Unique = append(out.Unique, item(l))
		}
	}
	b, _ := json.Marshal(out)
	p.mu.Lock()
	changed := string(b) != p.lastLayout
	p.lastLayout = string(b)
	p.mu.Unlock()
	if changed {
		p.Emit("layouts", string(b))
	}
}

// LastLayouts returns the last "layouts" JSON (for late subscribers).
func (p *Player) LastLayouts() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastLayout
}

// ---- XMR ----

func (p *Player) ensureXMR(ctx context.Context, reg *Registration) {
	key := reg.Settings["xmrCmsKey"]
	url := xmrURL(p.Cfg.CMSURL, reg.Settings["xmrWebSocketAddress"])
	p.mu.Lock()
	defer p.mu.Unlock()
	if key == "" || (p.xmr != nil && p.xmr.Key == key && p.xmr.URL == url) {
		return
	}
	if p.xmrCancel != nil {
		p.xmrCancel()
	}
	p.xmr = &XMR{URL: url, Key: key, Channel: p.Cfg.XMRChannel, OnAction: p.onXMR}
	xctx, cancel := context.WithCancel(ctx)
	p.xmrCancel = cancel
	go p.xmr.Run(xctx)
}

func (p *Player) stopXMR() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.xmrCancel != nil {
		p.xmrCancel()
	}
}

// onXMR handles what the core can do itself and forwards everything to the platform.
func (p *Player) onXMR(action string, raw []byte) {
	log.Printf("xmr: %s", action)
	switch action {
	case "collectNow":
		p.CollectNow()
	case "purgeAll":
		entries, _ := os.ReadDir(p.Cfg.LibraryDir)
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				os.RemoveAll(filepath.Join(p.Cfg.LibraryDir, e.Name()))
			}
		}
		p.mu.Lock()
		p.done = map[string]bool{} // missingFiles() now forces a fresh RequiredFiles
		p.mu.Unlock()
		p.CollectNow()
	case "commandAction":
		var m struct{ CommandCode string }
		json.Unmarshal(raw, &m)
		go p.runCommand(m.CommandCode)
	case "dataUpdate":
		var m struct {
			WidgetID any `json:"widgetId"`
		}
		json.Unmarshal(raw, &m)
		go p.refreshWidget(fmt.Sprint(m.WidgetID))
	}
	// screenShot, changeLayout, overlayLayout, revertToSchedule,
	// triggerWebhook, criteriaUpdate, clearStatsAndLogs: the platform decides.
	p.Emit("xmr", string(raw))
}

func (p *Player) refreshWidget(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	data, err := p.xmds.GetData(ctx, id)
	if err != nil {
		log.Printf("xmr: dataUpdate %s: %v", id, err)
		return
	}
	if n := safeName(id + ".json"); n != "" {
		writeAtomic(filepath.Join(p.Cfg.LibraryDir, n), []byte(data))
	}
}

// SubmitScreenshot sends a JPEG taken by the platform.
func (p *Player) SubmitScreenshot(jpeg []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return p.xmds.SubmitScreenShot(ctx, jpeg)
}

// ---- status ----

func (p *Player) statusJSON() string {
	s := map[string]any{
		"deviceName":         p.Cfg.DisplayName,
		"lanIpAddress":       lanIP(),
		"timeZone":           time.Local.String(),
		"lastCommandSuccess": false,
	}
	if total, free, ok := diskSpace(p.Cfg.LibraryDir); ok {
		s["totalSpace"], s["availableSpace"] = total, free
	}
	// GUESS: the core does not know what XLR is showing; report the first layout in the loop.
	var l struct{ Loop []layoutItem }
	if json.Unmarshal([]byte(p.LastLayouts()), &l) == nil && len(l.Loop) > 0 && l.Loop[0].LayoutID != 0 {
		s["currentLayoutId"] = l.Loop[0].LayoutID
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func (p *Player) emitStatus(code, msg string) {
	p.mu.Lock()
	n := 0
	for _, ok := range p.done {
		if ok {
			n++
		}
	}
	total := len(p.files)
	xmrUp := p.xmr != nil && p.xmr.Connected()
	s := map[string]any{"code": code, "message": msg, "filesDone": n, "filesTotal": total,
		"xmrConnected": xmrUp, "lastCollection": time.Now().Format(time.RFC3339),
		"hardwareKey": p.Cfg.HardwareKey}
	if p.reg != nil && p.reg.Status == 0 {
		s["rotation"] = p.reg.Rotation()
	}
	b, _ := json.Marshal(s)
	p.lastStatus = string(b)
	p.mu.Unlock()
	p.Emit("status", string(b))
}

// ---- helpers ----

// safeName keeps CMS-supplied names inside the library dir.
func safeName(n string) string {
	n = filepath.Base(filepath.Clean("/" + n))
	if n == "/" || n == "." || strings.HasPrefix(n, ".") {
		return ""
	}
	return n
}

// localizeLinks rewrites CMS links like ...xmds.php?file=bundle.min.js&... to the bare
// file name, so widget HTML and font CSS load from our /files/ (electron does the same).
var fileLinkRe = regexp.MustCompile(`(?i)(?:https?://|/)[^"'()\s]*?[?&]file=([^&"'()\s]+)[^"'()\s]*`)

func localizeLinks(s string) string {
	return fileLinkRe.ReplaceAllString(s, "$1")
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".part"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func macAddress() string {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback == 0 && len(i.HardwareAddr) > 0 {
			return i.HardwareAddr.String()
		}
	}
	return ""
}

func lanIP() string {
	c, err := net.Dial("udp", "192.0.2.1:9") // no packets are sent; picks the outbound interface
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}
