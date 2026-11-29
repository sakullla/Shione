package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestRemoteExecutorRoundTrip(t *testing.T) {
	var received ExecRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token-1" {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/run":
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			writeTestJSON(w, ExecResult{
				TaskID: received.TaskID, BackendID: received.BackendID, Attempt: received.Attempt,
				Measurements: []model.Measurement{{
					TaskID: received.TaskID, BackendID: received.BackendID, NodeID: "n1",
					ItemID: "latency.tcp", Status: model.StatusSuccess, HasValue: true, Value: 12,
					Attempt: received.Attempt,
				}},
			})
		case "/status":
			if r.URL.Query().Get("task_id") != "task-1" || r.URL.Query().Get("attempt") != "2" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			writeTestJSON(w, ExecStatus{State: ExecCompleted})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	executor := NewRemoteExecutor(RemoteOptions{BackendID: "b1", Endpoint: server.URL + "/", Token: "token-1"})
	result, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "task-1", BackendID: "b1", Attempt: 2,
		Nodes:     []model.ProxyNode{{InstanceID: "n1", Name: "n1"}},
		Selection: latencySelection("latency.tcp"),
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if received.TaskID != "task-1" || received.BackendID != "b1" || received.Attempt != 2 {
		t.Fatalf("request not delivered: %+v", received)
	}
	if len(result.Measurements) != 1 || result.Measurements[0].Value != 12 {
		t.Fatalf("result = %+v", result)
	}
	status, err := executor.Status(context.Background(), "task-1", "b1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != ExecCompleted {
		t.Fatalf("status = %+v", status)
	}
}

func TestRemoteExecutorReportsTransportFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream password=secret is down", http.StatusBadGateway)
	}))
	defer server.Close()
	executor := NewRemoteExecutor(RemoteOptions{BackendID: "b1", Endpoint: server.URL})
	if _, err := executor.Run(context.Background(), ExecRequest{TaskID: "t", BackendID: "b1", Attempt: 1}); err == nil {
		t.Fatal("expected an error for a non-2xx remote response")
	}
}

func writeTestJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
