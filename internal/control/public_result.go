package control

import (
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"net/netip"
	"strings"
)

func publicItems(s model.ItemSelection) model.ItemSelection {
	for i := range s.Offered {
		item := &s.Offered[i]
		item.Description = netinfo.Mask(item.Description)
		item.Label = netinfo.Mask(item.Label)
		if item.ID == "service.openai" {
			item.Label = "OpenAI API"
		}
	}
	return s
}
func publicPreview(p Preview) Preview {
	p.Selection = publicItems(p.Selection)
	for i := range p.Nodes {
		p.Nodes[i].Name = netinfo.Mask(p.Nodes[i].Name)
		p.Nodes[i].Source.Reference = netinfo.Mask(p.Nodes[i].Source.Reference)
	}
	for i := range p.Invalid {
		p.Invalid[i].Name = netinfo.Mask(p.Invalid[i].Name)
		p.Invalid[i].Message = netinfo.Mask(p.Invalid[i].Message)
	}
	for i := range p.Failures {
		p.Failures[i].Message = netinfo.Mask(p.Failures[i].Message)
	}
	for i := range p.Warnings {
		p.Warnings[i] = netinfo.Mask(p.Warnings[i])
	}
	for i := range p.Duplicates {
		p.Duplicates[i] = netinfo.Mask(p.Duplicates[i])
	}
	p.Input.Value = netinfo.Mask(p.Input.Value)
	p.Input.FileName = netinfo.Mask(p.Input.FileName)
	return p
}

func (c *Controller) publicResult(r *TaskResult, nodes []model.ProxyNode) {
	r.Selection = publicItems(r.Selection)

	r.NodeEntrances = make(map[string][]netinfo.Network)
	for _, n := range nodes {
		r.NodeNames[n.InstanceID] = netinfo.Mask(n.Name)
		if ip, err := netip.ParseAddr(strings.Trim(n.Server, "[]")); err == nil {
			r.NodeEntrances[n.InstanceID] = []netinfo.Network{c.geo.Describe(ip, "")}
		}
	}
	for i := range r.Measurements {
		m := &r.Measurements[i]
		m.Network = nil
		m.Entries = nil
		safeNetworkText := ""
		if m.ItemID == "topology.node_entry" && m.HasText {
			var display []string
			var found []netinfo.Network
			for _, s := range strings.Fields(m.Text) {
				if ip, err := netip.ParseAddr(s); err == nil {
					n := c.geo.Describe(ip, "")
					found = append(found, n)
					display = append(display, n.String())
				}
			}
			if len(found) > 0 {
				m.Entries = found
				if len(r.NodeEntrances[m.NodeID]) == 0 {
					r.NodeEntrances[m.NodeID] = found
				}
				safeNetworkText = strings.Join(display, " / ")
			}
		}
		for _, prefix := range []string{"ExitIP: ", "EntryIP: "} {
			if strings.HasPrefix(m.Text, prefix) {
				raw, loc, _ := strings.Cut(strings.TrimPrefix(m.Text, prefix), " Location: ")
				if addr, err := netip.ParseAddr(raw); err == nil {
					info := c.geo.Describe(addr, netinfo.Mask(loc))
					m.Network = &info
					safeNetworkText = info.String()
				}
			}
		}
		if safeNetworkText != "" {
			m.Text = safeNetworkText
		} else {
			m.Text = netinfo.Mask(m.Text)
		}
		m.Message = netinfo.Mask(m.Message)
		model.ReviewServiceEvidence(m)
		m.DescribeServiceRegion()
		if m.ItemID == "network.dns" && m.HasText && netinfo.Flag(m.Text) != "" {
			m.Text = netinfo.Region(m.Text)
		}
	}
	for i := range r.ScriptRuns {
		r.ScriptRuns[i].Message = netinfo.Mask(r.ScriptRuns[i].Message)
	}
	if r.Failure != nil {
		r.Failure = publicFailure(r.Failure)
	}
	for i := range r.BackendRuns {
		if f := r.BackendRuns[i].Failure; f != nil {
			f.Message = netinfo.Mask(f.Message)
		}
	}
}

func publicFailure(f *model.Failure) *model.Failure {
	if f == nil {
		return nil
	}
	v := *f
	v.Message = netinfo.Mask(v.Message)
	if v.Message == "no test item completed successfully" {
		v.Message = "本次检测没有成功项，可在节点观测中查看原因。"
	}
	return &v
}
