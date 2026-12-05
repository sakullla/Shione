package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// reportTimestampFormat mirrors internal/report: generated-at stamps carry the
// zone abbreviation of time.Local.
const reportTimestampFormat = "2006-01-02 15:04 MST"

func keepLocal(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
}

func TestConfigureTimezone(t *testing.T) {
	keepLocal(t)
	at := time.Date(2026, 12, 5, 4, 30, 0, 0, time.UTC)

	var warn bytes.Buffer
	configureTimezone("Asia/Shanghai", &warn)
	got := at.In(time.Local).Format(reportTimestampFormat)
	if got != "2026-12-05 12:30 CST" || warn.Len() != 0 {
		t.Fatalf("Asia/Shanghai: %q (warning %q)", got, warn.String())
	}
	if offset := at.In(time.Local).Format("-07:00"); offset != "+08:00" {
		t.Fatalf("offset %q", offset)
	}

	// The POSIX ":zone" form is accepted.
	configureTimezone(":Europe/Berlin", &warn)
	if got := at.In(time.Local).Format(reportTimestampFormat); got != "2026-12-05 05:30 CET" || warn.Len() != 0 {
		t.Fatalf("Europe/Berlin: %q (warning %q)", got, warn.String())
	}

	// An unknown zone does not stop the process: it warns and uses UTC.
	configureTimezone("Invalid/Zone", &warn)
	if time.Local != time.UTC {
		t.Fatalf("invalid zone left time.Local = %v", time.Local)
	}
	if got := at.In(time.Local).Format(reportTimestampFormat); got != "2026-12-05 04:30 UTC" {
		t.Fatalf("fallback: %q", got)
	}
	if !strings.Contains(warn.String(), `TZ="Invalid/Zone"`) || !strings.Contains(warn.String(), "using UTC") {
		t.Fatalf("warning: %q", warn.String())
	}

	// An empty TZ keeps the platform default.
	time.Local = time.FixedZone("TEST", 3600)
	configureTimezone("  ", &warn)
	if time.Local.String() != "TEST" {
		t.Fatalf("empty TZ changed time.Local to %v", time.Local)
	}
}

func TestCheckGeoReportsMissingDatabases(t *testing.T) {
	var out, errOut bytes.Buffer
	err := checkGeo(t.TempDir(), &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "country database") || !strings.Contains(err.Error(), "asn database") {
		t.Fatalf("missing databases: %v", err)
	}
}

func TestAgentDeprecationNamesReplacement(t *testing.T) {
	for _, want := range []string{"deprecated", "shione-agent", "same arguments"} {
		if !strings.Contains(agentDeprecation, want) || !strings.Contains(agentUsage, "shione-agent") {
			t.Fatalf("deprecation text lacks %q", want)
		}
	}
}
