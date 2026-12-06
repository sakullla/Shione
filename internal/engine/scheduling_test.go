package engine

import (
	"context"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func TestDNSCanFinishDuringLatencySampling(t *testing.T) {
	dnsDone := make(chan struct{})
	prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
		if req.URL == "https://latency.test/" {
			select {
			case <-dnsDone:
			case <-time.After(2 * time.Second):
				return FetchResult{}, context.DeadlineExceeded
			}
		}
		return FetchResult{StatusCode: 200, Body: ipAPIEchoBody}, nil
	}}
	e := New(Config{Prober: prober, LatencySamples: 1,
		Targets: []Target{{Purpose: PurposeLatency, URL: "https://latency.test/"}, {Purpose: PurposeDNS, URL: DefaultDNSEchoURL}},
		Measured: func(m model.Measurement) {
			if m.ItemID == ItemDNSRegion {
				close(dnsDone)
			}
		},
	}, nil)
	ids := []string{ItemPacketLoss, ItemHTTP, ItemDNSRegion}
	got := e.RunNode(t.Context(), &fakePath{}, Batch{Selection: selectionOf(ids...)})
	for i, id := range ids {
		if got[i].ItemID != id || got[i].Status != model.StatusSuccess {
			t.Fatalf("%s: %+v", id, got[i])
		}
	}
	if !got[0].HasValue || got[0].Value != 0 {
		t.Fatalf("loss=%+v", got[0])
	}
}
