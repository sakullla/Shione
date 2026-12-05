package compat

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
	"go.yaml.in/yaml/v3"
)

var slaveMatrices = map[string]string{
	engine.ItemDownload: MatrixPerSecondSpeed, engine.ItemUpload: MatrixPerSecondUpload,
	engine.ItemTCPPing: MatrixRTTPing, engine.ItemHTTP: MatrixHTTPPing,
}

// SlaveOptionSupports reports whether a MiaoSpeed slave configured with opt
// can execute the given Shione engine item ID.
func SlaveOptionSupports(opt Configs, id string) bool {
	switch id {
	case engine.ItemDownload:
		return opt.DownloadURL != ""
	case engine.ItemUpload:
		return opt.ApiVersion >= 3 && opt.UploadURL != ""
	case engine.ItemTCPPing, engine.ItemHTTP:
		return opt.PingAddress != ""
	}
	return false
}

func (c *SlaveClient) Supports(id string) bool {
	return SlaveOptionSupports(c.config.Option, id)
}

// Probe signs a normal request with no test matrices for forward slaves, or
// checks whether an authenticated msr-v1 session is connected for reverse
// slaves. No outbound measurement through any node is requested.
func (c *SlaveClient) Probe(ctx context.Context) error {
	if c.config.Reverse {
		if !c.ReverseConnected() {
			return rejected("no connected reverse slave session")
		}
		return nil
	}
	n := Node{"shione-check", "name: shione-check\ntype: socks5\nserver: 127.0.0.1\nport: 1\n"}
	r := c.request(newTaskID(), []Node{n}, []MatrixEntry{})
	res, err := c.exchange(ctx, r)
	if err != nil {
		return err
	}
	if res.Request.Basics.ID != r.Basics.ID || len(res.Results) != 1 {
		return errors.New("unexpected slave probe response")
	}
	return nil
}

func (c *SlaveClient) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func (c *SlaveClient) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	out := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	var matrices []MatrixEntry
	for _, item := range req.Selection.Selected {
		if typ := slaveMatrices[item]; c.Supports(item) {
			matrices = append(matrices, MatrixEntry{Type: typ})
		}
	}
	if len(matrices) == 0 {
		out.Failure = &model.Failure{Code: "unsupported", Message: "slave does not support the selected items", Owner: model.OwnerBackend}
		return out, nil
	}
	var nodes []Node
	for _, n := range req.Nodes {
		if len(n.Config) == 0 {
			return out, errors.New("missing node payload")
		}
		fields := maps.Clone(n.Config)
		fields["name"] = n.InstanceID
		raw, err := yaml.Marshal(fields)
		if err != nil {
			return out, errors.New("cannot encode node")
		}
		nodes = append(nodes, Node{Name: n.InstanceID, Payload: string(raw)})
	}
	r := c.request(req.TaskID, nodes, matrices)
	result, err := c.exchange(ctx, r)
	if err != nil {
		var refusal rejected
		if errors.As(err, &refusal) {
			out.Failure = &model.Failure{Code: "slave_rejected", Owner: model.OwnerBackend, Message: refusal.Error()}
			return out, nil
		}
		return out, err
	}
	if result.Request.Basics.ID != req.TaskID {
		return out, errors.New("unexpected slave task ID")
	}
	byID := make(map[string][]MatrixResponse)
	for _, slot := range result.Results {
		byID[slot.ProxyInfo.Name] = slot.Matrices
	}
	for _, n := range req.Nodes {
		for _, id := range req.Selection.Selected {
			item, _ := req.Selection.Item(id)
			m := model.Measurement{TaskID: req.TaskID, BackendID: req.BackendID, NodeID: n.InstanceID, ItemID: id, Unit: item.Unit, Kind: item.Kind, Direction: item.Direction, Status: model.StatusFailed, FailureOwner: model.OwnerBackend, Message: "slave returned no usable measurement"}
			typ := slaveMatrices[id]
			if !c.Supports(id) {
				m.Status = model.StatusUnsupported
				m.Message = "unsupported slave matrix"
			}
			for _, v := range byID[n.InstanceID] {
				if v.Type != typ {
					continue
				}
				if id == engine.ItemDownload || id == engine.ItemUpload {
					var data perSecondSpeed
					if json.Unmarshal([]byte(v.Payload), &data) != nil || data.Average == 0 {
						break
					}
					m.Value = float64(data.Average) * 8 / 1e6
					for i, s := range data.Speeds {
						m.Samples = append(m.Samples, model.Sample{Offset: time.Duration(i+1) * time.Second, Value: float64(s) * 8 / 1e6})
					}
					stats := engine.SampleStats(m.Samples)
					stats.Peak = float64(data.Max) * 8 / 1e6
					m.Stats = &stats
				} else {
					var data valueUint16
					if json.Unmarshal([]byte(v.Payload), &data) != nil || data.Value == 0 || data.Value == 65535 {
						break
					}
					m.Value = float64(data.Value)
				}
				m.HasValue = true
				m.Status = model.StatusSuccess
				m.FailureOwner = ""
				m.Message = ""
				break
			}
			out.Measurements = append(out.Measurements, m)
		}
	}
	return out, nil
}
