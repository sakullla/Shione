package integration

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	D "github.com/miekg/dns"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// startSubscriptionDNS is the subscription's private nameserver. It is the
// only place where proxy.fixture.test resolves (to the local test proxy).
func startSubscriptionDNS(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var queries atomic.Int32
	srv := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, req *D.Msg) {
		resp := new(D.Msg)
		resp.SetReply(req)
		for _, q := range req.Question {
			if strings.EqualFold(q.Name, "proxy.fixture.test.") {
				queries.Add(1)
				if q.Qtype == D.TypeA {
					resp.Answer = append(resp.Answer, &D.A{Hdr: D.RR_Header{Name: q.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 60}, A: net.IPv4(127, 0, 0, 1).To4()})
				}
			}
		}
		_ = w.WriteMsg(resp)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String(), &queries
}

// subscriptionWithDNS is a full client configuration whose node server only
// resolves through its hosts mapping plus its own nameserver.
func subscriptionWithDNS(dnsAddr string, proxyPort int) string {
	return fmt.Sprintf(`hosts:
  node.fixture.test: proxy.fixture.test
dns:
  enable: true
  listen: 0.0.0.0:1053
  ipv6: false
  nameserver:
    - udp://%s
  proxy-server-nameserver:
    - udp://127.0.0.1:1053
proxies:
  - name: "Working"
    type: socks5
    server: node.fixture.test
    port: %d
`, dnsAddr, proxyPort)
}

// TestSubscriptionDNSOnLocalAndAgentBackends runs the same subscription on the
// in-process backend and on a reverse-connected agent with the real kernel:
// the node server is reachable only when the subscription's hosts/dns
// settings are honored on the executing backend.
func TestSubscriptionDNSOnLocalAndAgentBackends(t *testing.T) {
	t.Setenv("SHIONE_GEO_AUTO_UPDATE", "false")
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)
	dnsAddr, queries := startSubscriptionDNS(t)

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen: "127.0.0.1:0", Admins: []string{"root"}, AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{Mode: "bearer", Tokens: map[string]string{"root-token": "root", "alice-token": "alice"}},
		},
		Users:   []User{{ID: "alice", Grant: true}},
		Targets: append(latencyTargets(target), Target{Purpose: "exit_echo", URL: target.URL + "/ip"}),
	})
	if err != nil {
		t.Fatalf("start standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	base := app.ControlURL()
	recorder := &recordingClient{}
	client := &http.Client{Timeout: 30 * time.Second, Transport: recorder}
	input := control.InputRequest{Kind: model.InputNativeYAML, Value: subscriptionWithDNS(dnsAddr, proxy.Port())}
	items := []string{engine.ItemTCPPing, engine.ItemNodeEntry}
	params := control.Params{LatencySamples: 2, TimeoutSeconds: 20, SingleTimeoutSeconds: 3}

	runOn := func(backendID string) {
		t.Helper()
		var created model.TaskStatus
		if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
			Input: input, Items: items, Backends: []string{backendID}, Params: &params,
		}, &created); code != http.StatusCreated {
			t.Fatalf("create task on %s status = %d: %s", backendID, code, recorder.all())
		}
		var final model.TaskStatus
		waitFor(t, 60*time.Second, "task on "+backendID, func() bool {
			if getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &final) != http.StatusOK {
				return false
			}
			return final.State.Terminal()
		})
		var result control.TaskResult
		if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &result); code != http.StatusOK {
			t.Fatalf("result status = %d", code)
		}
		nodeID := nodeIDByName(result.ResultSet, "Working")
		latency, ok := result.Find(nodeID, engine.ItemTCPPing, backendID)
		if !ok || latency.Status != model.StatusSuccess || !latency.HasValue {
			t.Fatalf("%s: latency through the subscription-resolved node = %+v (task %s %+v)", backendID, latency, final.State, final.Failure)
		}
		entry, ok := result.Find(nodeID, engine.ItemNodeEntry, backendID)
		if !ok || entry.Status != model.StatusSuccess || !strings.Contains(entry.Text, "127.0.0.") {
			t.Fatalf("%s: entry must reuse the subscription resolution: %+v", backendID, entry)
		}
	}

	// In-process backend.
	runOn(app.Config().Backend.ID)
	if queries.Load() == 0 {
		t.Fatal("the subscription nameserver was never asked")
	}

	// Reverse-connected agent.
	var issued control.AgentEnrollmentIssued
	if code := postJSON(t, client, base+"/v1/admin/agent-enrollments", "root-token", control.AgentEnrollmentInput{Name: "edge"}, &issued); code != http.StatusCreated {
		t.Fatalf("create enrollment status = %d", code)
	}
	dataDir := filepath.Join(t.TempDir(), "agent")
	var agentLog syncBuffer
	p := startAgent(t, agent.Options{DataDir: dataDir, Server: base + "/", Code: issued.Code, Log: &agentLog})
	select {
	case <-p.connected:
	case err := <-p.done:
		t.Fatalf("agent stopped: %v\n%s", err, agentLog.String())
	case <-time.After(60 * time.Second):
		t.Fatalf("agent never connected\n%s", agentLog.String())
	}
	st, _, err := agent.LoadState(dataDir)
	if err != nil || !st.Enrolled() {
		t.Fatalf("agent state = %+v err=%v", st, err)
	}
	if code := postJSON(t, client, base+"/v1/admin/backends", "root-token", control.BackendInput{
		ID: st.BackendID, Name: "edge", Targets: []engine.Target{{Purpose: "latency", URL: target.URL}, {Purpose: "exit_echo", URL: target.URL + "/ip"}},
	}, nil); code != http.StatusOK {
		t.Fatalf("save agent targets status = %d", code)
	}
	waitFor(t, 30*time.Second, "agent targets applied", func() bool {
		return strings.Contains(agentLog.String(), "applied 2 detection targets")
	})
	before := queries.Load()
	runOn(st.BackendID)
	if queries.Load() == before {
		t.Fatal("the agent did not use the subscription nameserver")
	}

	// The private nameserver never appears in any API response.
	if all := recorder.all(); strings.Contains(all, dnsAddr) || strings.Contains(all, "proxy.fixture.test") {
		t.Fatal("an API response exposed the subscription DNS settings")
	}
}
