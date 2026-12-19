package telegram

import (
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

func TestBGPUsageAndReply(t *testing.T) {
	e := newBotEnv(t, false)
	e.send(200, "/bgp")
	m := e.api.cardAt(t, 200, 0)
	if m.Reply.MessageID != 1 || !strings.Contains(m.Text, "/bgp &lt;AS编号&gt;") || !strings.Contains(m.Text, "/bgp AS13335") {
		t.Fatal(m)
	}
	setupGroup(t, e)
	e.groupSend(t, 200, 77, "/bgp@TestBot")
	g := e.api.cardAt(t, -10001, 77)
	if g.Reply.MessageID != 50 || g.Text != m.Text {
		t.Fatal(g)
	}
	zero := uint64(0)
	text := bgpText(langEN, control.BGPSummary{ASN: 1, Holder: "<org>", IPv4: &zero, Partial: true})
	if strings.Contains(text, "<org>") || !strings.Contains(text, "IPv4 0") || !strings.Contains(text, "IPv6 —") || !strings.Contains(text, "Some data") {
		t.Fatal(text)
	}
}
func TestKoipyQueryAliases(t *testing.T) {
	cmd, q, _, args := splitCommandQuery("/testurl?rule=foo&sort=ras&speedScheduling=sequential https://example.org")
	p, err := parseTestArgs(langZH, q, args, sourceNone, nil)
	if cmd != "test" || err != nil || p.Launch.Preset != "foo" || p.Launch.Overrides.SortBy != model.SortDownloadDesc || p.Launch.Overrides.BackendMode != model.BackendModeSerial {
		t.Fatal(cmd, p, err)
	}
	if _, err := parseTestArgs(langZH, "r=a&rule=b", args, sourceNone, nil); err == nil {
		t.Fatal("conflicting rules")
	}
	e := newBotEnv(t, false)
	e.send(200, "/testurl?r=unconfigured "+nativeYAML)
	if len(e.tasks("200")) != 0 {
		t.Fatal("unknown rule started task")
	}
	e.send(200, "/testurl "+nativeYAML)
	if len(e.tasks("200")) != 1 {
		t.Fatal("testurl failed to launch")
	}
}
