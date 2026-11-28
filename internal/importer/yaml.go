package importer

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

var errNoProxies = errors.New("document has no proxies list")

// yamlDocument accepts both a full Clash/Mihomo document and a bare list.
type yamlDocument struct {
	Proxies []map[string]any `yaml:"proxies"`
}

// parseYAMLNodes extracts the raw proxies list without narrowing any field.
func parseYAMLNodes(data []byte) ([]map[string]any, error) {
	if len(trimSpaceBytes(data)) == 0 {
		return nil, errNoProxies
	}
	var doc yamlDocument
	if err := yaml.Unmarshal(data, &doc); err == nil && doc.Proxies != nil {
		return normalizeList(doc.Proxies), nil
	}
	var list []map[string]any
	if err := yaml.Unmarshal(data, &list); err == nil && list != nil {
		return normalizeList(list), nil
	}
	var single map[string]any
	if err := yaml.Unmarshal(data, &single); err == nil && single != nil {
		if _, ok := single["type"]; ok {
			return []map[string]any{normalizeMap(single)}, nil
		}
	}
	return nil, errNoProxies
}

func normalizeList(in []map[string]any) []map[string]any {
	out := make([]map[string]any, len(in))
	for i, item := range in {
		out[i] = normalizeMap(item)
	}
	return out
}

func normalizeMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = normalizeValue(v)
	}
	return out
}

func normalizeValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		return normalizeMap(value)
	case map[any]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[fmt.Sprint(k)] = normalizeValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = normalizeValue(item)
		}
		return out
	case []map[string]any:
		return normalizeList(value)
	default:
		return v
	}
}

func trimSpaceBytes(b []byte) []byte {
	start := 0
	for start < len(b) && isSpace(b[start]) {
		start++
	}
	end := len(b)
	for end > start && isSpace(b[end-1]) {
		end--
	}
	return b[start:end]
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}
