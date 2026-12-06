package importer

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/model"
)

var errNoProxies = errors.New("document has no proxies list")

// yamlEntry is one raw sequence item. A non-map item keeps err so the importer
// can report it without discarding sibling nodes.
type yamlEntry struct {
	index  int
	line   int
	config map[string]any
	err    error
}

// parseYAMLEntries extracts proxies one item at a time. Decoding the whole
// document into a typed []map[string]any makes one scalar/null item abort or
// panic the entire import, so the document is walked as yaml.Node instead.
func parseYAMLEntries(data []byte) ([]yamlEntry, *model.ResolverProfile, error) {
	if len(trimSpaceBytes(data)) == 0 {
		return nil, nil, errNoProxies
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, nil, errNoProxies
	}
	root := doc.Content[0]
	switch root.Kind {
	case yaml.MappingNode:
		if seq := mappingValue(root, "proxies"); seq != nil {
			if seq.Kind != yaml.SequenceNode {
				return nil, nil, errors.New("proxies is not a sequence")
			}
			return decodeSequence(seq), resolverFromNode(root), nil
		}
		if mappingValue(root, "type") != nil {
			cfg, err := decodeMapping(root)
			return []yamlEntry{{index: 0, line: root.Line, config: cfg, err: err}}, resolverFromNode(root), nil
		}
		return nil, nil, errNoProxies
	case yaml.SequenceNode:
		return decodeSequence(root), nil, nil
	default:
		return nil, nil, errNoProxies
	}
}

func decodeSequence(seq *yaml.Node) []yamlEntry {
	entries := make([]yamlEntry, 0, len(seq.Content))
	for idx, item := range seq.Content {
		entry := yamlEntry{index: idx, line: item.Line}
		switch item.Kind {
		case yaml.MappingNode:
			entry.config, entry.err = decodeMapping(item)
		default:
			entry.err = fmt.Errorf("proxy entry must be a mapping, got %s", nodeKind(item))
		}
		entries = append(entries, entry)
	}
	return entries
}

func decodeMapping(node *yaml.Node) (map[string]any, error) {
	var raw map[string]any
	if err := node.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode proxy mapping: %w", err)
	}
	return normalizeMap(raw), nil
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func nodeKind(node *yaml.Node) string {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Tag == "!!null" {
			return "null"
		}
		return "scalar"
	case yaml.SequenceNode:
		return "sequence"
	case yaml.AliasNode:
		return "alias"
	default:
		return "unknown"
	}
}

func normalizeMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	for k, v := range in {
		in[k] = normalizeValue(v)
	}
	return in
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
		for i, item := range value {
			value[i] = normalizeValue(item)
		}
		return value
	case []map[string]any:
		out := make([]map[string]any, len(value))
		for i, item := range value {
			out[i] = normalizeMap(item)
		}
		return out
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
