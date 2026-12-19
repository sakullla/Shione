package compat

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestMiaoSpeedLinks(t *testing.T) {
	link := func(s string) string { return "miaospeed://" + base64.StdEncoding.EncodeToString([]byte(s)) }
	one := link(`{"Binder":"localhost:8765","Token":"key","Path":"api","MiaoKoSignedTLS":true,"NoSpeedFlag":true,"EnableUploadSpeedFlag":true}`)
	two := "miaospeed://" + base64.RawURLEncoding.EncodeToString([]byte(`{"Binder":"[::1]:8765","Token":"key2","Path":"/ws"}`))
	a, err := ParseSlaveImport(one + "\r\n\n" + two)
	if err != nil || len(a) != 2 {
		t.Fatal(err)
	}
	if !a[0].TLS || a[0].SkipVerify || a[0].MTLS || a[0].Path != "/api" || a[0].Token != "key" || a[0].Option.ApiVersion != 3 || a[0].Option.DownloadURL != "" || a[0].Option.UploadURL == "" || a[1].Option.DownloadURL == "" || a[1].Option.UploadURL != "" || a[0].ID == a[1].ID {
		t.Fatal("invalid registration fields")
	}
	for _, s := range []string{one + "\n" + one, one + "\nid: bad", "miaospeed://secret", link(`{"Binder":"localhost:0","Token":"secret"}`), link(`{"Binder":"localhost:443","Token":"secret","Path":"../bad"}`), link(`{"Binder":"localhost:443"}`)} {
		if got, err := ParseSlaveImport(s); err == nil || got != nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("unexpected import or unsafe error")
		}
	}
}
func TestKoipyReverseComment(t *testing.T) {
	raw := "type: miaospeed\nreverse: true\ntoken: key\ncomment: "
	for _, name := range []string{"west-1", "出口 1"} {
		a, err := ParseSlaveImport(raw + name)
		if err != nil || len(a) != 1 || !registrationName.MatchString(a[0].ID) || a[0].Comment != name || name == "west-1" && a[0].ID != name {
			t.Fatal(name, err)
		}
		if _, err := ParseSlavesYAML([]byte(raw+name), t.TempDir()); err == nil {
			t.Fatal("missing static listener")
		}
	}
}
