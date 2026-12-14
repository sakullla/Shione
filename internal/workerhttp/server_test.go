package workerhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type fakeExecutor struct {
	runs []worker.ExecRequest
}

func (f *fakeExecutor) Run(_ context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	f.runs = append(f.runs, req)
	return worker.ExecResult{Failure: &model.Failure{Message: "dial tcp 192.0.2.10:443 failed"}}, nil
}

func (f *fakeExecutor) Status(_ context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	if taskID == "" {
		return worker.ExecStatus{}, errors.New("missing task")
	}
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func do(t *testing.T, h http.Handler, method, target, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthAndAuthorization(t *testing.T) {
	exec := &fakeExecutor{}
	h := New(exec, " secret ")
	if rec := do(t, h, http.MethodGet, "/healthz", "", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"worker"`) {
		t.Fatalf("healthz: %d %s", rec.Code, rec.Body)
	}
	body := `{"task_id":"t1","backend_id":"b1","attempt":2}`
	if rec := do(t, h, http.MethodPost, "/run", body, "wrong"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/run", strings.NewReader(body))
	req.Header.Set("X-TideEcho-Worker-Token", "secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("token header: %d %s", rec.Code, rec.Body)
	}
	var result worker.ExecResult
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	// Identity is filled from the request and failure text is redacted.
	if result.TaskID != "t1" || result.BackendID != "b1" || result.Attempt != 2 || result.Failure == nil {
		t.Fatalf("result: %+v", result)
	}
	if len(exec.runs) != 1 {
		t.Fatalf("runs: %d", len(exec.runs))
	}
}

func TestRequestValidation(t *testing.T) {
	h := New(&fakeExecutor{}, "")
	if rec := do(t, h, http.MethodPost, "/run", `{"task_id":"t"} {}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("trailing JSON: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/status?task_id=t&backend_id=b&attempt=0", "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("attempt 0: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/status?task_id=t&backend_id=b&attempt=1", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	// A plain executor has no managed or journal operations.
	if rec := do(t, h, http.MethodGet, "/capabilities", "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("capabilities: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodPost, "/journals/j1/start", "{}", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("journal: %d", rec.Code)
	}
}

// The package must stay free of control-plane dependencies so the
// lightweight agent can link it.
func TestDependenciesStayLight(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go tool not on PATH")
	}
	out, err := exec.Command(goTool, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		for _, banned := range []string{"/internal/control", "/internal/web", "/internal/report", "/internal/telegram", "/internal/compat", "/internal/integration"} {
			if strings.HasSuffix(pkg, banned) || strings.Contains(pkg, banned+"/") {
				t.Fatalf("workerhttp depends on %s", pkg)
			}
		}
	}
}

// A remote worker receives the subscription resolver profile with the run
// request, and a request from an older control service (no field) still runs.
func TestRunCarriesResolverProfile(t *testing.T) {
	exec := &fakeExecutor{}
	h := New(exec, "")
	body := `{"task_id":"t1","backend_id":"b1","attempt":1,"resolver":{"hosts":{"node.example":["edge.example"]},"nameserver":["https://doh.example/dns-query"]}}`
	if rec := do(t, h, http.MethodPost, "/run", body, ""); rec.Code != http.StatusOK {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, http.MethodPost, "/run", `{"task_id":"t2","backend_id":"b1","attempt":1}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("legacy run: %d %s", rec.Code, rec.Body)
	}
	if len(exec.runs) != 2 {
		t.Fatalf("runs: %d", len(exec.runs))
	}
	p := exec.runs[0].Resolver
	if p == nil || p.Hosts["node.example"][0] != "edge.example" || p.Nameserver[0] != "https://doh.example/dns-query" {
		t.Fatalf("resolver = %+v", p)
	}
	if exec.runs[1].Resolver != nil {
		t.Fatalf("legacy request resolver = %+v", exec.runs[1].Resolver)
	}
}

type managedStubExecutor struct {
	fakeExecutor
	caps worker.Capabilities
}

func (m *managedStubExecutor) Start(context.Context, worker.ExecRequest) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecPending}, nil
}

func (m *managedStubExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecCanceled}, nil
}

func (m *managedStubExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return m.caps, nil
}

func TestCapabilitiesEndpointReturnsVersionAndKernel(t *testing.T) {
	h := New(&managedStubExecutor{caps: worker.Capabilities{Cancellation: true, Metered: true}}, "")
	rec := do(t, h, http.MethodGet, "/capabilities", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("capabilities: %d %s", rec.Code, rec.Body)
	}
	var caps worker.Capabilities
	if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil {
		t.Fatal(err)
	}
	if caps.Version == "" {
		t.Fatalf("capabilities version empty: %s", rec.Body)
	}
	if caps.Kernel.Name != "mihomo" || caps.Kernel.CoreVersion == "" {
		t.Fatalf("capabilities kernel = %+v, body = %s", caps.Kernel, rec.Body)
	}
}
