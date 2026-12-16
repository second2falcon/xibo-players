package mobile

import (
	"fmt"
	"net"
	"testing"
)

type nopListener struct{ logs chan string }

func (nopListener) OnLayouts(string)     {}
func (nopListener) OnXmr(string, string) {}
func (nopListener) OnStatus(string)      {}
func (nopListener) OnPower(string)       {}
func (n nopListener) OnLog(line string) {
	select {
	case n.logs <- line:
	default:
	}
}

// Stop must free the port so an immediate Start works (seen on Fire TV).
func TestStopThenStart(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	cfg := fmt.Sprintf(`{"cmsUrl":"http://127.0.0.1:1","cmsKey":"k","port":%d}`, port)
	nl := nopListener{make(chan string, 64)}
	for i := 0; i < 3; i++ {
		if err := Start(cfg, t.TempDir(), nl); err != nil {
			t.Fatalf("start %d: %v", i, err)
		}
		Stop()
	}
	if len(nl.logs) == 0 {
		t.Error("no log lines reached OnLog")
	}
}
