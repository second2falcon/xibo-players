package core

import (
	"bufio"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

// fakeCMS answers just enough XMDS v7 and XMR for one full collection.
type fakeCMS struct {
	*httptest.Server
	mu    sync.Mutex
	calls map[string]int
	inv   string
	fault string
	xmrOK chan struct{}
}

func soap(op, part, body string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ns1="urn:xmds"><SOAP-ENV:Body><ns1:` +
		op + `Response><` + part + ` xsi:type="xsd:string">` + html.EscapeString(body) + `</` + part + `></ns1:` + op + `Response></SOAP-ENV:Body></SOAP-ENV:Envelope>`
}

var (
	jpeg   = []byte("not really a jpeg")
	xlf    = []byte(`<layout width="1920" height="1080" code="lobby"><region id="1"/></layout>`)
	sum    = func(b []byte) string { h := md5.Sum(b); return hex.EncodeToString(h[:]) }
	widget = `<html><script src="https://cms.example/xmds.php?file=bundle.min.js&amp;displayId=1&amp;X-Amz-Signature=abc"></script></html>`
)

func newFakeCMS(t *testing.T) *fakeCMS {
	f := &fakeCMS{calls: map[string]int{}, xmrOK: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("/dl/1.jpg", func(w http.ResponseWriter, r *http.Request) { w.Write(jpeg) })
	mux.Handle("/xmr", websocket.Handler(func(ws *websocket.Conn) {
		var init struct{ Type, Key, Channel string }
		if websocket.JSON.Receive(ws, &init) != nil || init.Type != "init" || init.Key != "xmrkey" || init.Channel == "" {
			return // the real XMR closes on a bad key
		}
		websocket.Message.Send(ws, "H")
		old := fmt.Sprintf(`{"action":"purgeAll","createdDt":%q,"ttl":10}`, time.Now().Add(-time.Hour).Format(time.RFC3339))
		websocket.Message.Send(ws, old) // expired: must be ignored
		websocket.Message.Send(ws, fmt.Sprintf(`{"action":"collectNow","createdDt":%q,"ttl":120}`, time.Now().Format(time.RFC3339)))
		f.xmrOK <- struct{}{}
		io.Copy(io.Discard, ws)
	}))
	mux.HandleFunc("/xmds.php", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.URL.Query()["what"]; ok {
			io.WriteString(w, "7")
			return
		}
		body, _ := io.ReadAll(r.Body)
		m := r.URL.Query().Get("method")
		f.mu.Lock()
		f.calls[m]++
		f.mu.Unlock()
		if !strings.Contains(string(body), `<serverKey xsi:type="xsd:string">key&amp;1</serverKey>`) {
			w.WriteHeader(500)
			io.WriteString(w, `<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/"><SOAP-ENV:Body><SOAP-ENV:Fault><faultcode>Sender</faultcode><faultstring>bad server key</faultstring></SOAP-ENV:Fault></SOAP-ENV:Body></SOAP-ENV:Envelope>`)
			return
		}
		switch m {
		case "registerDisplay":
			if !strings.Contains(string(body), "<clientType xsi:type=\"xsd:string\">linux<") {
				t.Errorf("clientType not linux: %s", body)
			}
			io.WriteString(w, soap("RegisterDisplay", "ActivationMessage", `<?xml version="1.0"?>
<display status="0" code="READY" message="ok" checkRf="rf1" checkSchedule="s1"><collectInterval type="int">60</collectInterval><xmrCmsKey type="string">xmrkey</xmrCmsKey><xmrWebSocketAddress type="string"/></display>`))
		case "requiredFiles":
			io.WriteString(w, soap("RequiredFiles", "RequiredFilesXml", fmt.Sprintf(`<files>
<file type="media" id="1" size="%d" md5="%s" download="http" path="%s/dl/1.jpg" saveAs="1.jpg"/>
<file type="layout" id="5" size="%d" md5="%s" download="xmds" path="5"/>
<file type="resource" id="2" layoutid="5" regionid="1" mediaid="2" updated="1"/>
<file type="media" id="9" size="3" md5="x" download="http" path="%s/dl/1.jpg" saveAs="../../etc/evil"/>
<purge><item id="3" storedAs="old.jpg"/></purge></files>`, len(jpeg), sum(jpeg), f.URL, len(xlf), sum(xlf), f.URL)))
		case "getFile":
			io.WriteString(w, soap("GetFile", "file", base64.StdEncoding.EncodeToString(xlf)))
		case "getResource":
			io.WriteString(w, soap("GetResource", "resource", widget))
		case "mediaInventory":
			f.mu.Lock()
			f.inv = string(body)
			f.mu.Unlock()
			io.WriteString(w, soap("MediaInventory", "success", "true"))
		case "schedule":
			io.WriteString(w, soap("Schedule", "ScheduleXml", `<schedule><default file="5"/>
<layout file="5" fromdt="2000-01-01 00:00:00" todt="2099-01-01 00:00:00" scheduleid="11" priority="0" shareOfVoice="0" duration="60"/>
<layout file="77" fromdt="2000-01-01 00:00:00" todt="2099-01-01 00:00:00" scheduleid="12" priority="1"/></schedule>`))
		case "reportFaults":
			f.mu.Lock()
			f.fault = string(body)
			f.mu.Unlock()
			io.WriteString(w, soap("ReportFaults", "success", "true"))
		case "notifyStatus":
			io.WriteString(w, soap("NotifyStatus", "success", "true"))
		default:
			t.Errorf("unexpected method %s", m)
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeCMS) count(m string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[m]
}

func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestCollectionAndXMR(t *testing.T) {
	cms := newFakeCMS(t)
	lib := t.TempDir()
	os.WriteFile(filepath.Join(lib, "old.jpg"), []byte("x"), 0o644)
	if err := AddFault(lib, 2001, "crash burst: 5 in 10 min"); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)

	var mu sync.Mutex
	events := map[string][]string{}
	p := &Player{Cfg: Config{CMSURL: cms.URL, CMSKey: "key&1", LibraryDir: lib, Port: port},
		Emit: func(e, d string) { mu.Lock(); events[e] = append(events[e], d); mu.Unlock() }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.Run(ctx)
	<-p.Started()
	if r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/events", port)); err == nil {
		buf := make([]byte, 64)
		n, _ := io.ReadAtLeast(r.Body, buf, 30)
		r.Body.Close()
		if !strings.HasPrefix(string(buf[:n]), "event: layouts\ndata: {\"loop\":[{\"layoutId\":0") {
			t.Errorf("no splash on connect: %q", buf[:n])
		}
	}

	select {
	case <-cms.xmrOK:
	case <-time.After(10 * time.Second):
		t.Fatal("XMR never initialised")
	}
	// collectNow over XMR must cause a second RegisterDisplay; the expired purgeAll must not run.
	deadline := time.Now().Add(10 * time.Second)
	for cms.count("registerDisplay") < 2 {
		if time.Now().After(deadline) {
			t.Fatal("collectNow did not trigger a collection")
		}
		time.Sleep(50 * time.Millisecond)
	}

	for name, want := range map[string]string{"1.jpg": string(jpeg), "5.xlf": string(xlf),
		"layout_5_region_1_media_2.html": `<html><script src="bundle.min.js"></script></html>`} {
		got, err := os.ReadFile(filepath.Join(lib, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(lib, "old.jpg")); !os.IsNotExist(err) {
		t.Error("purge item not deleted")
	}
	if _, err := os.Stat(filepath.Join(lib, "evil")); err == nil {
		t.Error("traversal name should be flattened, md5 mismatch should reject it")
	}

	cms.mu.Lock()
	inv := cms.inv
	cms.mu.Unlock()
	if !strings.Contains(inv, `id=&#34;1&#34; size=&#34;17&#34; md5=&#34;`+sum(jpeg)+`&#34; complete=&#34;1&#34;`) ||
		!strings.Contains(inv, `id=&#34;9&#34; size=&#34;3&#34; md5=&#34;x&#34; complete=&#34;0&#34;`) {
		t.Errorf("media inventory wrong: %s", inv)
	}
	cms.mu.Lock()
	fault := cms.fault
	cms.mu.Unlock()
	if !strings.Contains(fault, `&#34;code&#34;:2001,&#34;reason&#34;:&#34;crash burst: 5 in 10 min&#34;`) {
		t.Errorf("fault not reported: %s", fault)
	}
	if cms.count("requiredFiles") != 2 || cms.count("schedule") != 1 {
		// RF again because file 9 failed; schedule only once (checksum unchanged).
		t.Errorf("calls: %v", cms.calls)
	}

	// Layout 77 has higher priority but no file, so layout 5 plays.
	mu.Lock()
	layouts := events["layouts"]
	mu.Unlock()
	if len(layouts) == 0 {
		t.Fatal("no layouts event")
	}
	var l struct {
		Loop, Unique []layoutItem
	}
	json.Unmarshal([]byte(layouts[len(layouts)-1]), &l)
	if len(l.Loop) != 1 || l.Loop[0].LayoutID != 5 || l.Loop[0].Path != "5.xlf" || l.Loop[0].Code != "lobby" || l.Loop[0].ScheduleID != 11 {
		t.Errorf("loop = %+v", l.Loop)
	}

	// Local server: files, no dotfiles, SSE replays layouts.
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	if r, _ := http.Get(base + "/files/1.jpg"); r == nil || r.StatusCode != 200 {
		t.Error("/files/1.jpg not served")
	}
	if r, _ := http.Get(base + "/files/.identity.json"); r == nil || r.StatusCode != 404 {
		t.Error(".identity.json must not be served")
	}
	r, err := http.Get(base + "/events")
	if err != nil {
		t.Fatal(err)
	}
	line1, _ := bufio.NewReader(r.Body).ReadString('\n')
	r.Body.Close()
	if line1 != "event: layouts\n" {
		t.Errorf("SSE first line %q", line1)
	}

	// Restart with the CMS unreachable: the saved schedule plays straight away, not the splash.
	cancel()
	off := make(chan string, 10)
	p2 := &Player{Cfg: Config{CMSURL: "http://127.0.0.1:1", CMSKey: "key&1", LibraryDir: lib, Port: freePort(t)},
		Emit: func(e, d string) {
			if e == "layouts" {
				off <- d
			}
		}}
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	go p2.Run(ctx2)
	select {
	case d := <-off:
		var l2 struct{ Loop []layoutItem }
		json.Unmarshal([]byte(d), &l2)
		if len(l2.Loop) != 1 || l2.Loop[0].LayoutID != 5 || l2.Loop[0].Code != "lobby" {
			t.Errorf("offline restart loop = %s", d)
		}
	case <-time.After(5 * time.Second):
		t.Error("no layouts after offline restart")
	}
}

func TestRegisterFault(t *testing.T) {
	cms := newFakeCMS(t)
	x := &XMDS{CMSURL: cms.URL, ServerKey: "wrong", HardwareKey: "h"}
	if _, err := x.RegisterDisplay(context.Background(), RegisterArgs{}); err == nil || !strings.Contains(err.Error(), "bad server key") {
		t.Errorf("want SOAP fault, got %v", err)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"a.jpg": "a.jpg", "../../etc/passwd": "passwd", ".identity.json": "", "": "", "/": ""} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRotation(t *testing.T) {
	for orientation, want := range map[string]int{"": 0, "-1": 0, "0": 0, "1": 90, "8": 180, "9": 270} {
		r, err := parseRegistration(`<display status="0" code="READY"><orientation>` + orientation + `</orientation></display>`)
		if err != nil {
			t.Fatal(err)
		}
		if got := r.Rotation(); got != want {
			t.Errorf("orientation %q: rotation %d, want %d", orientation, got, want)
		}
	}
}

func TestDisplayCodeActivation(t *testing.T) {
	cms := newFakeCMS(t)
	var gens, polls int
	var mu sync.Mutex
	act := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/generateCode":
			var b struct{ HardwareId, Type string }
			json.NewDecoder(r.Body).Decode(&b)
			if b.HardwareId == "" || b.Type != "linux" {
				http.Error(w, "bad request", 400)
				return
			}
			gens++
			io.WriteString(w, `{"user_code":"ABC123","device_code":"dev"}`)
		case "/getDetails":
			if r.URL.Query().Get("user_code") != "ABC123" || r.URL.Query().Get("device_code") != "dev" {
				http.Error(w, "unknown code", 404)
				return
			}
			if polls++; polls < 2 {
				io.WriteString(w, `{"message":"pending"}`)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"cmsAddress": cms.URL + "/", "cmsKey": "key&1"})
		}
	}))
	defer act.Close()
	activationURL, activationPoll = act.URL, 10*time.Millisecond
	defer func() { activationURL, activationPoll = "https://auth.signlicence.co.uk", 12500*time.Millisecond }()

	lib := t.TempDir()
	run := func() (*Player, context.CancelFunc, chan []string) {
		statuses := make(chan []string, 100)
		p := &Player{Cfg: Config{LibraryDir: lib, Port: freePort(t)}, Emit: func(e, d string) {
			if e == "status" {
				var s struct{ Code, Message string }
				json.Unmarshal([]byte(d), &s)
				statuses <- []string{s.Code, s.Message}
			}
		}}
		ctx, cancel := context.WithCancel(context.Background())
		go p.Run(ctx)
		<-p.Started()
		return p, cancel, statuses
	}
	waitRegister := func(n int) {
		deadline := time.Now().Add(10 * time.Second)
		for cms.count("registerDisplay") < n {
			if time.Now().After(deadline) {
				t.Fatalf("no registerDisplay #%d", n)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	p, cancel, statuses := run()
	if s := <-statuses; s[0] != "ACTIVATION" || !strings.Contains(s[1], "ABC123") {
		t.Errorf("first status = %v, want the display code", s)
	}
	waitRegister(1)
	r, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/info", p.Cfg.Port))
	if err != nil {
		t.Fatal(err)
	}
	var info struct {
		CMSURL string `json:"cmsUrl"`
	}
	json.NewDecoder(r.Body).Decode(&info)
	r.Body.Close()
	if info.CMSURL != cms.URL {
		t.Errorf("/info cmsUrl = %q, want %q", info.CMSURL, cms.URL)
	}
	cancel()

	// Restart: the claimed CMS is remembered, no new code.
	_, cancel, _ = run()
	defer cancel()
	n := cms.count("registerDisplay")
	waitRegister(n + 1)
	mu.Lock()
	defer mu.Unlock()
	if gens != 1 {
		t.Errorf("generateCode called %d times, want 1", gens)
	}
}
