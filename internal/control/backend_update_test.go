package control

import (
	"context"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// TestRegisterBackendUpdateKeepsReportedFacts checks that re-posting a
// backend without kernel/capacity (as the Web hidden toggle does) keeps what
// the backend reported and its registration time, while a new address or
// kind starts over.
func TestRegisterBackendUpdateKeepsReportedFacts(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	clock := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return clock }

	kernel := model.KernelVersion{Name: "mihomo", CoreVersion: "1.19.0", Source: "github.com/metacubex/mihomo"}
	capacity := model.Capacity{MaxConcurrentTasks: 2, MaxConcurrentNodes: 8, MaxBandwidthMbps: 500}
	failure := &model.Failure{Code: "probe", Message: "slow"}
	for _, tc := range []struct {
		id   string
		kind model.BackendKind
		addr string
	}{
		{"remote-a", model.BackendRemote, "http://127.0.0.1:19999"},
		{"miao-a", model.BackendMiaoSpeed, "ws://127.0.0.1:19998"},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			clock = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
			first := clock
			if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
				ID: tc.id, Name: "A", Kind: tc.kind, Address: tc.addr, State: model.BackendDegraded,
				Kernel: kernel, Capacity: capacity,
			}); err != nil {
				t.Fatal(err)
			}
			// A health check records a failure on the stored backend.
			stored, err := env.ctrl.store.loadBackend(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			stored.Failure = failure
			if err := env.ctrl.store.putBackend(stored, clock, "root"); err != nil {
				t.Fatal(err)
			}

			// Toggle hidden later, posting what the list shows (no kernel,
			// capacity or failure).
			clock = clock.Add(time.Hour)
			hidden := true
			got, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
				ID: tc.id, Name: "A", Kind: tc.kind, Address: tc.addr, State: model.BackendDegraded, Hidden: &hidden,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !got.Hidden {
				t.Fatal("hidden not saved")
			}
			if got.Kernel != kernel || got.Capacity != capacity {
				t.Fatalf("reported facts cleared: kernel=%+v capacity=%+v", got.Kernel, got.Capacity)
			}
			if !got.Registered.Equal(first) || !got.LastSeen.Equal(first) {
				t.Fatalf("times reset: registered=%v last_seen=%v", got.Registered, got.LastSeen)
			}
			if got.Failure == nil || got.Failure.Message != "slow" {
				t.Fatalf("failure dropped: %+v", got.Failure)
			}
			reloaded, err := env.ctrl.store.loadBackend(tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if reloaded.Kernel != kernel || reloaded.Capacity != capacity || !reloaded.Hidden || !reloaded.Registered.Equal(first) {
				t.Fatalf("stored backend = %+v", reloaded)
			}

			// An explicit kernel/capacity still replaces the stored one.
			newer := model.KernelVersion{Name: "mihomo", CoreVersion: "1.19.1"}
			got, err = env.ctrl.RegisterBackend(ctx, "root", BackendInput{
				ID: tc.id, Name: "A", Kind: tc.kind, Address: tc.addr, State: model.BackendOnline,
				Kernel: newer, Capacity: model.Capacity{MaxConcurrentNodes: 1},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Kernel != newer || got.Capacity.MaxConcurrentNodes != 1 || !got.Hidden {
				t.Fatalf("explicit update = %+v", got)
			}
			// A changed state is a new observation: last seen moves, the old
			// failure goes; registration still stays.
			if !got.LastSeen.Equal(clock) || got.Failure != nil || !got.Registered.Equal(first) {
				t.Fatalf("state change = last_seen %v failure %+v registered %v", got.LastSeen, got.Failure, got.Registered)
			}

			// A new address is a different server: nothing reported carries over.
			got, err = env.ctrl.RegisterBackend(ctx, "root", BackendInput{
				ID: tc.id, Name: "A", Kind: tc.kind, Address: tc.addr + "/v2", State: model.BackendOnline,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Kernel != (model.KernelVersion{}) || got.Capacity != (model.Capacity{}) {
				t.Fatalf("new address kept old facts: %+v", got)
			}
			if !got.Registered.Equal(first) {
				t.Fatalf("registration reset on address change: %v", got.Registered)
			}
		})
	}
}
