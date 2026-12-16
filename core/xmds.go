package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// XMDS is a minimal SOAP 1.1 client for the CMS's xmds.php (schema v7).
// Envelopes are hand-built, as the electron player does; no SOAP library.
type XMDS struct {
	CMSURL      string
	ServerKey   string
	HardwareKey string
	Version     int // 0 = ask the CMS (GET xmds.php?what)
	HTTP        *http.Client

	mu           sync.Mutex
	blockedUntil map[string]time.Time // per-method 429 cooldowns
}

// ErrRateLimited is returned while the CMS has asked us to wait (HTTP 429).
var ErrRateLimited = errors.New("xmds: rate limited")

// Param is one SOAP part: name, xsd type and value.
type Param struct{ Name, Type, Value string }

func str(name, value string) Param { return Param{name, "xsd:string", value} }

func (x *XMDS) client() *http.Client {
	if x.HTTP != nil {
		return x.HTTP
	}
	return http.DefaultClient
}

// SchemaVersion returns the CMS's XMDS version, caching it.
func (x *XMDS) SchemaVersion(ctx context.Context) (int, error) {
	if x.Version > 0 {
		return x.Version, nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", x.CMSURL+"/xmds.php?what", nil)
	resp, err := x.client().Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("xmds: %s did not return a schema version", x.CMSURL)
	}
	x.Version = v
	return v, nil
}

// Call runs one SOAP operation and returns the text of the first part in the response
// (ActivationMessage, RequiredFilesXml, success, file, ...).
func (x *XMDS) Call(ctx context.Context, op string, params ...Param) (string, error) {
	method := strings.ToLower(op[:1]) + op[1:]

	x.mu.Lock()
	if until, ok := x.blockedUntil[method]; ok && time.Now().Before(until) {
		x.mu.Unlock()
		return "", ErrRateLimited
	}
	x.mu.Unlock()

	ver, err := x.SchemaVersion(ctx)
	if err != nil {
		return "", err
	}

	var b bytes.Buffer
	b.WriteString(`<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" xmlns:tns="urn:xmds" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xsd="http://www.w3.org/2001/XMLSchema"><soap:Body soap:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><tns:`)
	b.WriteString(op + ">")
	all := append([]Param{str("serverKey", x.ServerKey), str("hardwareKey", x.HardwareKey)}, params...)
	for _, p := range all {
		fmt.Fprintf(&b, `<%s xsi:type="%s">`, p.Name, p.Type)
		xml.EscapeText(&b, []byte(p.Value))
		fmt.Fprintf(&b, `</%s>`, p.Name)
	}
	b.WriteString("</tns:" + op + "></soap:Body></soap:Envelope>")

	url := fmt.Sprintf("%s/xmds.php?v=%d&method=%s", x.CMSURL, ver, method)
	req, _ := http.NewRequestWithContext(ctx, "POST", url, &b)
	req.Header.Set("Content-Type", "text/xml; charset=utf-8")
	resp, err := x.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		wait := 300 // electron's default when Retry-After is missing
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			wait = s
		}
		x.mu.Lock()
		if x.blockedUntil == nil {
			x.blockedUntil = map[string]time.Time{}
		}
		x.blockedUntil[method] = time.Now().Add(time.Duration(wait) * time.Second)
		x.mu.Unlock()
		return "", ErrRateLimited
	}

	// Faults come back as HTTP 500 with a SOAP body, so parse whatever we got.
	text, fault, err := firstPart(resp.Body)
	if err != nil {
		return "", fmt.Errorf("xmds %s: HTTP %d: %w", op, resp.StatusCode, err)
	}
	if fault != "" {
		return "", fmt.Errorf("xmds %s: %s", op, fault)
	}
	return text, nil
}

// firstPart walks Envelope/Body/<OpResponse>/<part> and returns part's text,
// or the faultstring of a SOAP fault.
func firstPart(r io.Reader) (text, fault string, err error) {
	d := xml.NewDecoder(r)
	depth := 0
	inFault := false
	for {
		tok, err := d.Token()
		if err != nil {
			return "", "", fmt.Errorf("no response part: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 3 && t.Name.Local == "Fault" {
				inFault = true
			}
			if inFault && t.Name.Local == "faultstring" {
				var s string
				d.DecodeElement(&s, &t)
				return "", s, nil
			}
			if depth == 4 && !inFault {
				var s string
				if err := d.DecodeElement(&s, &t); err != nil {
					return "", "", err
				}
				return s, "", nil
			}
		case xml.EndElement:
			depth--
			if depth == 2 && inFault {
				return "", "unknown SOAP fault", nil
			}
		}
	}
}

// ---- RegisterDisplay ----

type Registration struct {
	Status        int    // 0 = ready
	Code          string // READY, WAITING, ADDED...
	Message       string
	CheckRF       string
	CheckSchedule string
	Timezone      string
	Settings      map[string]string // child elements of <display>, e.g. collectInterval, xmrCmsKey
	Commands      map[string]string // display profile commands: code -> commandString
	Tags          map[string]string // display tags: name -> value ("" when the tag has none)
}

// Rotation is the clockwise screen rotation in degrees (0, 90, 180 or 270). The linux display
// profile has no orientation setting, so it comes from a display tag "rotation" (per display,
// wins) or a display profile command with code "rotation" (per profile), value e.g. "90".
func (r *Registration) Rotation() int {
	for _, v := range []string{r.Tags["rotation"], r.Commands["rotation"]} {
		if d, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && d%90 == 0 {
			return (d%360 + 360) % 360
		}
	}
	return 0
}

func (r *Registration) Int(name string, def int) int {
	if v, err := strconv.Atoi(r.Settings[name]); err == nil {
		return v
	}
	return def
}

type RegisterArgs struct {
	DisplayName, ClientType, ClientVersion, MacAddress, XMRChannel, OperatingSystem string
	ClientCode                                                                      int
}

func (x *XMDS) RegisterDisplay(ctx context.Context, a RegisterArgs) (*Registration, error) {
	msg, err := x.Call(ctx, "RegisterDisplay",
		str("displayName", a.DisplayName),
		str("clientType", a.ClientType),
		str("clientVersion", a.ClientVersion),
		Param{"clientCode", "xsd:int", strconv.Itoa(a.ClientCode)},
		str("macAddress", a.MacAddress),
		str("xmrChannel", a.XMRChannel),
		str("operatingSystem", a.OperatingSystem),
		str("licenceResult", ""),
	)
	if err != nil {
		return nil, err
	}
	return parseRegistration(msg)
}

func parseRegistration(msg string) (*Registration, error) {
	var doc struct {
		Status        int        `xml:"status,attr"`
		Code          string     `xml:"code,attr"`
		Message       string     `xml:"message,attr"`
		CheckRF       string     `xml:"checkRf,attr"`
		CheckSchedule string     `xml:"checkSchedule,attr"`
		Timezone      string     `xml:"timezone,attr"`
		Children      []xmlChild `xml:",any"`
	}
	if err := xml.Unmarshal([]byte(msg), &doc); err != nil {
		return nil, fmt.Errorf("RegisterDisplay: %w", err)
	}
	r := &Registration{doc.Status, doc.Code, doc.Message, doc.CheckRF, doc.CheckSchedule, doc.Timezone,
		map[string]string{}, map[string]string{}, map[string]string{}}
	for _, c := range doc.Children {
		switch c.XMLName.Local {
		case "commands": // <commands><code><commandString>..</commandString>...</code></commands>
			for _, cmd := range c.Children {
				for _, f := range cmd.Children {
					if f.XMLName.Local == "commandString" {
						r.Commands[cmd.XMLName.Local] = strings.TrimSpace(f.Text)
					}
				}
			}
		case "tags": // <tags><tag><tagName>..</tagName><tagValue>..</tagValue></tag></tags>
			for _, tag := range c.Children {
				var name, value string
				for _, f := range tag.Children {
					switch f.XMLName.Local {
					case "tagName":
						name = strings.TrimSpace(f.Text)
					case "tagValue":
						value = strings.TrimSpace(f.Text)
					}
				}
				r.Tags[name] = value
			}
		default:
			r.Settings[c.XMLName.Local] = strings.TrimSpace(c.Text)
		}
	}
	return r, nil
}

type xmlChild struct {
	XMLName  xml.Name
	Text     string     `xml:",chardata"`
	Children []xmlChild `xml:",any"`
}

// ---- RequiredFiles ----

type RequiredFile struct {
	Type           string `xml:"type,attr"` // media, layout, resource, dependency, widget
	ID             string `xml:"id,attr"`
	Size           int64  `xml:"size,attr"`
	MD5            string `xml:"md5,attr"`
	Download       string `xml:"download,attr"` // http or xmds
	Path           string `xml:"path,attr"`
	SaveAs         string `xml:"saveAs,attr"`
	FileType       string `xml:"fileType,attr"`
	LayoutID       string `xml:"layoutid,attr"`
	RegionID       string `xml:"regionid,attr"`
	MediaID        string `xml:"mediaid,attr"`
	UpdateInterval int    `xml:"updateInterval,attr"`
}

// LocalName is the file name the player stores this file under (same names as electron,
// because XLR asks for them). Empty if the CMS gave nothing usable.
func (f RequiredFile) LocalName() string { return safeName(f.localName()) }

func (f RequiredFile) localName() string {
	switch f.Type {
	case "resource":
		return fmt.Sprintf("layout_%s_region_%s_media_%s.html", f.LayoutID, f.RegionID, f.MediaID)
	case "widget":
		return f.ID + ".json"
	}
	if f.SaveAs != "" {
		return f.SaveAs
	}
	if f.Download == "xmds" && f.Type == "media" {
		return f.Path
	}
	if f.Type == "layout" {
		return f.ID + ".xlf"
	}
	return ""
}

type FileList struct {
	Files []RequiredFile `xml:"file"`
	Purge []struct {
		ID       string `xml:"id,attr"`
		StoredAs string `xml:"storedAs,attr"`
	} `xml:"purge>item"`
}

func (x *XMDS) RequiredFiles(ctx context.Context) (*FileList, error) {
	msg, err := x.Call(ctx, "RequiredFiles")
	if err != nil {
		return nil, err
	}
	var fl FileList
	if err := xml.Unmarshal([]byte(msg), &fl); err != nil {
		return nil, fmt.Errorf("RequiredFiles: %w", err)
	}
	return &fl, nil
}

// GetFile fetches one chunk of a file the CMS sends over XMDS (download="xmds").
func (x *XMDS) GetFile(ctx context.Context, f RequiredFile, offset, length int64) ([]byte, error) {
	var b64 string
	var err error
	off := Param{"chunkOffset", "xsd:double", strconv.FormatInt(offset, 10)}
	if f.Type == "dependency" {
		b64, err = x.Call(ctx, "GetDependency", str("fileType", f.FileType), str("id", f.ID), off,
			Param{"chunkSize", "xsd:double", strconv.FormatInt(length, 10)})
	} else {
		b64, err = x.Call(ctx, "GetFile", Param{"fileId", "xsd:int", f.ID}, str("fileType", f.Type), off,
			Param{"chuckSize", "xsd:double", strconv.FormatInt(length, 10)}) // sic, the WSDL spells it chuckSize
	}
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
}

func (x *XMDS) GetResource(ctx context.Context, f RequiredFile) (string, error) {
	return x.Call(ctx, "GetResource", str("layoutId", f.LayoutID), str("regionId", f.RegionID), str("mediaId", f.MediaID))
}

func (x *XMDS) GetData(ctx context.Context, widgetID string) (string, error) {
	return x.Call(ctx, "GetData", str("widgetId", widgetID))
}

// ---- Reporting ----

// InventoryItem is one entry of MediaInventory.
type InventoryItem struct {
	File     RequiredFile
	Complete bool
}

func (x *XMDS) MediaInventory(ctx context.Context, items []InventoryItem) error {
	var b strings.Builder
	b.WriteString("<files>")
	now := time.Now().UnixMilli()
	for _, it := range items {
		f := it.File
		if f.Type == "widget" {
			continue // the CMS skips these anyway
		}
		c := 0
		if it.Complete {
			c = 1
		}
		fmt.Fprintf(&b, `<file type="%s" id="%s" size="%d" md5="%s" complete="%d" lastChecked="%d"`,
			esc(f.Type), esc(f.ID), f.Size, esc(f.MD5), c, now)
		if f.Type == "dependency" {
			fmt.Fprintf(&b, ` fileType="%s"`, esc(f.FileType))
		}
		b.WriteString("/>")
	}
	b.WriteString("</files>")
	_, err := x.Call(ctx, "MediaInventory", str("mediaInventory", b.String()))
	return err
}

func (x *XMDS) NotifyStatus(ctx context.Context, statusJSON string) error {
	_, err := x.Call(ctx, "NotifyStatus", str("status", statusJSON))
	return err
}

func (x *XMDS) SubmitScreenShot(ctx context.Context, jpeg []byte) error {
	_, err := x.Call(ctx, "SubmitScreenShot", Param{"screenShot", "xsd:base64Binary", base64.StdEncoding.EncodeToString(jpeg)})
	return err
}

func (x *XMDS) Schedule(ctx context.Context) (string, error) {
	return x.Call(ctx, "Schedule")
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s)) // also escapes quotes
	return b.String()
}
