package compat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Wire-level matrix identifiers. These strings are the fixed protocol
// identifiers sent by the original client; TideEcho resolves them to engine
// items in mapping.go.
const (
	MatrixRTTPing         = "TEST_PING_RTT"
	MatrixHTTPPing        = "TEST_PING_CONN"
	MatrixMaxRTTPing      = "TEST_PING_MAX_RTT"
	MatrixMaxHTTPPing     = "TEST_PING_MAX_CONN"
	MatrixTotalRTTPing    = "TEST_PING_TOTAL_RTT"
	MatrixTotalHTTPPing   = "TEST_PING_TOTAL_CONN"
	MatrixSDRTT           = "TEST_PING_SD_RTT"
	MatrixSDHTTP          = "TEST_PING_SD_CONN"
	MatrixHTTPCode        = "TEST_HTTP_CODE"
	MatrixPacketLoss      = "TEST_PING_PACKET_LOSS"
	MatrixHijack          = "TEST_HIJACK_DETECTION"
	MatrixUDPType         = "UDP_TYPE"
	MatrixInboundGeoIP    = "GEOIP_INBOUND"
	MatrixOutboundGeoIP   = "GEOIP_OUTBOUND"
	MatrixScriptTest      = "TEST_SCRIPT"
	MatrixAverageSpeed    = "SPEED_AVERAGE"
	MatrixMaxSpeed        = "SPEED_MAX"
	MatrixPerSecondSpeed  = "SPEED_PER_SECOND"
	MatrixAverageUpload   = "USPEED_AVERAGE"
	MatrixMaxUpload       = "USPEED_MAX"
	MatrixPerSecondUpload = "USPEED_PER_SECOND"
	MatrixSleep           = "DEBUG_SLEEP"
	MatrixInvalid         = "INVALID"
)

// Request is the fixed MiaoSpeed request envelope. Field order and names are
// load bearing: the challenge is computed over a canonical JSON rendering of
// this structure, so the order must match the reference layout.
type Request struct {
	Basics         Basics  `json:"Basics"`
	Options        Options `json:"Options"`
	Configs        Configs `json:"Configs"`
	Vendor         string  `json:"Vendor"`
	Nodes          []Node  `json:"Nodes"`
	RandomSequence string  `json:"RandomSequence"`
	Challenge      string  `json:"Challenge"`
}

// Basics identifies the calling bot and the logical slave.
type Basics struct {
	ID        string `json:"ID"`
	Slave     string `json:"Slave"`
	SlaveName string `json:"SlaveName"`
	Invoker   string `json:"Invoker"`
	Version   string `json:"Version"`
}

// Options carries the node filter and the requested matrices.
type Options struct {
	Filter   string        `json:"Filter"`
	Matrices []MatrixEntry `json:"Matrices"`
}

// MatrixEntry is one requested matrix. Params names a script for TEST_SCRIPT
// and is otherwise unused.
type MatrixEntry struct {
	Type   string `json:"Type"`
	Params string `json:"Params"`
}

// Configs is the merged V3 request configuration. Request clients that speak
// older API revisions leave the V3-only fields at their zero values; the
// signature canonicalisation projects them away for those revisions.
type Configs struct {
	STUNURL           string   `json:"STUNURL" yaml:"stunURL"`
	DownloadURL       string   `json:"DownloadURL" yaml:"downloadURL"`
	DownloadDuration  int64    `json:"DownloadDuration" yaml:"downloadDuration"`
	DownloadThreading int      `json:"DownloadThreading" yaml:"downloadThreading"`
	PingAverageOver   int      `json:"PingAverageOver" yaml:"pingAverageOver"`
	PingAddress       string   `json:"PingAddress" yaml:"pingAddress"`
	TaskRetry         int      `json:"TaskRetry" yaml:"taskRetry"`
	DNSServers        []string `json:"DNSServers" yaml:"dnsServer"`
	TaskTimeout       int      `json:"TaskTimeout" yaml:"taskTimeout"`
	Scripts           []Script `json:"Scripts" yaml:"scripts"`

	ApiVersion int `json:"ApiVersion" yaml:"apiVersion"`

	UploadURL       string `json:"UploadURL" yaml:"uploadURL"`
	UploadDuration  int64  `json:"UploadDuration" yaml:"uploadDuration"`
	UploadThreading int    `json:"UploadThreading" yaml:"uploadThreading"`
}

// Script is one script supplied with the task. Type is "media" or "ip";
// Content is the script source and TimeoutMillis limits one execution.
type Script struct {
	ID            string `json:"ID"`
	Type          string `json:"Type"`
	Content       string `json:"Content"`
	TimeoutMillis uint64 `json:"TimeoutMillis"`
}

// Node is one proxy payload. Payload is the Clash proxy mapping in YAML form.
type Node struct {
	Name    string `json:"Name"`
	Payload string `json:"Payload"`
}

// Response is the fixed MiaoSpeed response envelope. Exactly one of Error,
// Result and Progress is meaningful; the reference always emits all fields, so
// the zero values are preserved here.
type Response struct {
	ID               string      `json:"ID"`
	MiaoSpeedVersion string      `json:"MiaoSpeedVersion"`
	Error            string      `json:"Error"`
	Result           *TaskResult `json:"Result"`
	Progress         *Progress   `json:"Progress"`
}

// TaskResult is the terminal message body: the original request plus one entry
// slot per submitted node, in request order.
type TaskResult struct {
	Request Request     `json:"Request"`
	Results []EntrySlot `json:"Results"`
}

// Progress is one intermediate message. Queuing is the number of node slots
// not yet finished; Index is the finished slot's zero-based position.
type Progress struct {
	Index   int       `json:"Index"`
	Record  EntrySlot `json:"Record"`
	Queuing int       `json:"Queuing"`
}

// EntrySlot is one node's result. Matrices keeps request order.
type EntrySlot struct {
	Grouping       string           `json:"Grouping"`
	ProxyInfo      ProxyInfo        `json:"ProxyInfo"`
	InvokeDuration int64            `json:"InvokeDuration"`
	Matrices       []MatrixResponse `json:"Matrices"`
}

// ProxyInfo is the credential-free node identity shown by the client. Name
// must match the proxy name the client submitted so it can order results.
type ProxyInfo struct {
	Name    string `json:"Name"`
	Address string `json:"Address"`
	Type    string `json:"Type"`
}

// MatrixResponse is one measured matrix. Payload is a JSON document whose
// shape depends on Type.
type MatrixResponse struct {
	Type    string `json:"Type"`
	Payload string `json:"Payload"`
}

// Matrix payload shapes. They mirror the reference result data structures so
// existing clients keep parsing them without protocol changes.
type (
	valueUint16 struct {
		Value uint16 `json:"Value"`
	}
	valueUint64 struct {
		Value uint64 `json:"Value"`
	}
	valueInt struct {
		Value int `json:"Value"`
	}
	valueFloat struct {
		Value float64 `json:"Value"`
	}
	valueString struct {
		Value string `json:"Value"`
	}
	perSecondSpeed struct {
		Max     uint64   `json:"Max"`
		Average uint64   `json:"Average"`
		Speeds  []uint64 `json:"Speeds"`
	}
	totalValues struct {
		Values []uint16 `json:"Values"`
	}
	statusCodes struct {
		Values []int `json:"Values"`
	}
	scriptResult struct {
		Key         string `json:"Key"`
		Text        string `json:"Text"`
		Color       string `json:"Color"`
		Background  string `json:"Background"`
		TimeElapsed int64  `json:"TimeElapsed"`
	}
	hijackResult struct {
		SpeedIP string `json:"SpeedIP"`
		RealIP  string `json:"RealIP"`
		// Hijacked carries the engine's content comparison verdict as an
		// extra field; it is omitted when the comparison was undecidable (the
		// reference payload only has SpeedIP/RealIP).
		Hijacked *bool `json:"Hijacked,omitempty"`
	}
	geoResult struct {
		Domain    string     `json:"Domain"`
		MainStack *geoInfo   `json:"MainStack"`
		IPv4Stack []*geoInfo `json:"IPv4Stack"`
		IPv6Stack []*geoInfo `json:"IPv6Stack"`
	}
	// geoInfo keeps the reference's lower-case JSON names.
	geoInfo struct {
		Organization string  `json:"organization"`
		Longitude    float32 `json:"longitude"`
		Latitude     float32 `json:"latitude"`
		TimeZone     string  `json:"timezone"`
		ISP          string  `json:"isp"`
		ASN          int     `json:"asn"`
		ASNOrg       string  `json:"asn_organization"`
		Country      string  `json:"country"`
		IP           string  `json:"ip"`
		// ContinentCode is omitted when the engine has no continent mapping;
		// a country code is never used as a substitute.
		ContinentCode string `json:"continent_code,omitempty"`
		CountryCode   string `json:"country_code"`
		StackType     string `json:"stackType"`
	}
)

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ReverseProtocolV1 is the msr-v1 reverse WebSocket protocol identifier shared
// with upstream koipy and MiaoSpeed reverse agents.
const ReverseProtocolV1 = "msr-v1"

// ReverseTimestamp accepts both JSON integers (1700000000) and numeric JSON
// strings ("1700000000") during msr-v1 reverse handshakes, and marshals as a
// standard JSON integer.
type ReverseTimestamp int64

func (t *ReverseTimestamp) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*t = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*t = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("invalid reverse timestamp %q: %w", s, err)
		}
		*t = ReverseTimestamp(v)
		return nil
	}
	var v int64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	*t = ReverseTimestamp(v)
	return nil
}

func (t ReverseTimestamp) MarshalJSON() ([]byte, error) {
	return strconv.AppendInt(nil, int64(t), 10), nil
}

// ReverseHello is the client-to-server handshake frame for msr-v1 connections.
// Role is "", "session", or "control".
type ReverseHello struct {
	Type      string           `json:"Type"`
	Protocol  string           `json:"Protocol"`
	Nonce     string           `json:"Nonce"`
	Timestamp ReverseTimestamp `json:"Timestamp"`
	Sign      string           `json:"Sign"`
	Role      string           `json:"Role,omitempty"`
	Version   string           `json:"Version,omitempty"`
	Name      string           `json:"Name,omitempty"`
}

// ReverseAck is the server-to-client acknowledgment frame for msr-v1.
type ReverseAck struct {
	Type      string `json:"Type"`
	Protocol  string `json:"Protocol"`
	Sign      string `json:"Sign"`
	Version   string `json:"Version"`
	Name      string `json:"Name"`
	Timestamp int64  `json:"Timestamp"`
	SessionID string `json:"SessionID"`
	Heartbeat int    `json:"Heartbeat"`
	MaxTasks  int    `json:"MaxTasks,omitempty"`
	Pool      int    `json:"Pool"`
	Control   bool   `json:"Control"`
}

// ReverseScale instructs a reverse control peer to resize its session pool.
type ReverseScale struct {
	Type string `json:"Type"`
	Pool int    `json:"Pool"`
	Seq  uint64 `json:"Seq"`
}

// ReverseScaleAck acknowledges a ReverseScale command.
type ReverseScaleAck struct {
	Type  string `json:"Type"`
	Seq   uint64 `json:"Seq"`
	Pool  int    `json:"Pool"`
	Error string `json:"Error,omitempty"`
}

// ReverseControlMsg is a flexible envelope for msr-v1 control channel messages
// (scale, scale_ack, ping, pong, heartbeat, error).
type ReverseControlMsg struct {
	Type      string `json:"Type"`
	Pool      int    `json:"Pool,omitempty"`
	Seq       uint64 `json:"Seq,omitempty"`
	Timestamp int64  `json:"Timestamp,omitempty"`
	Error     string `json:"Error,omitempty"`
}
