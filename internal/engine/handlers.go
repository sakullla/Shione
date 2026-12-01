package engine

import (
	"context"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// nativeHandlers routes native item IDs to their detectors.
var nativeHandlers = map[string]func(context.Context, *run, model.TestItem) model.Measurement{
	ItemKernel:     kernelItem,
	ItemTCPPing:    tcpPingItem,
	ItemHTTP:       httpLatencyItem,
	ItemPacketLoss: packetLossItem,
	ItemDownload:   downloadItem,
	ItemUpload:     uploadItem,
	ItemEntryIP:    entryIPItem,
	ItemExitIP:     exitIPItem, ItemExitV4: exitIPItem, ItemExitV6: exitIPItem, ItemNodeEntry: nodeEntryItem,
	ItemUDP:            udpItem,
	ItemDNSRegion:      dnsItem,
	ItemIPRisk:         ipRiskItem,
	ItemSpeedHijack:    hijackItem,
	ItemSSH22:          sshItem,
	ItemSpeedTLSVerify: tlsVerifyItem,
}

// itemOffset returns the monotonic offset since the run started.
func (r *run) itemOffset() time.Duration {
	return r.engine.Config.Clock.Now().Sub(r.start)
}
