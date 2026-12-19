package compat

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
)

var registrationName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

const registrationScheme = "miaospeed://"

// ParseSlaveImport accepts an admin paste. Links never run a probe or set
// local file paths. In particular MiaoKoSignedTLS is not mutual TLS and
// does not constitute permission to disable certificate verification.
func ParseSlaveImport(raw string) ([]Slave, error) {
	raw = strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if !strings.HasPrefix(raw, registrationScheme) {
		return ParseSlavesYAML([]byte(raw), "")
	}
	invalid := errors.New("invalid miaospeed registration link")
	var result []Slave
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		payload, ok := strings.CutPrefix(line, registrationScheme)
		if !ok || len(payload) > 64<<10 || len(result) >= 128 {
			return nil, invalid
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			data, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
		}
		var v struct {
			Binder, Token, Path                string
			NoSpeedFlag, EnableUploadSpeedFlag bool
		}
		if err != nil || json.Unmarshal(data, &v) != nil || strings.TrimSpace(v.Token) == "" || strings.ContainsAny(v.Binder, "/@?#\\ \t\r\n%") || strings.ContainsAny(v.Path, "?#\\ \t\r\n") {
			return nil, invalid
		}
		host, port, err := net.SplitHostPort(v.Binder)
		n, portErr := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || portErr != nil || n == 0 {
			return nil, invalid
		}
		path := "/" + strings.TrimLeft(v.Path, "/")
		for _, seg := range strings.Split(path, "/") {
			if seg == ".." {
				return nil, invalid
			}
		}
		id := registrationID(v.Binder + path)
		if seen[id] {
			return nil, invalid
		}
		seen[id] = true
		opt := Configs{ApiVersion: 3, PingAddress: "https://cp.cloudflare.com/generate_204", PingAverageOver: 5, TaskTimeout: 5000, TaskRetry: 3}
		if !v.NoSpeedFlag {
			opt.DownloadURL = "https://speed.cloudflare.com/__down?bytes=100000000"
			opt.DownloadDuration = 8
			opt.DownloadThreading = 4
		}
		if v.EnableUploadSpeedFlag {
			opt.UploadURL = "https://speed.cloudflare.com/__up"
			opt.UploadDuration = 8
			opt.UploadThreading = 4
		}
		result = append(result, Slave{Type: "miaospeed", ID: id, Comment: v.Binder, Address: v.Binder, Path: path, Token: strings.TrimSpace(v.Token), TLS: true, Option: opt})
	}
	return result, nil
}

func registrationID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("ms-%x", sum[:6])
}
