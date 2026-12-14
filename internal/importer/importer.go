package importer

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// Importer applies one Options set to many requests.
type Importer struct {
	opts Options
}

// New returns an importer. Options are copied; the importer has no mutable
// state between imports. Unless a different validator is supplied, every
// imported entry is checked by the real pinned Mihomo kernel.
func New(opts Options) *Importer {
	if opts.Validator == nil {
		opts.Validator = nodes.NewKernel()
	}
	return &Importer{opts: opts}
}

type rawEntry struct {
	config   map[string]any
	index    int
	line     int
	name     string
	protocol string
}

func (i *Importer) Import(ctx context.Context, req Request) *Report {
	rep := &Report{Kind: req.Kind}
	if rep.Kind == "" {
		rep.Kind = KindAuto
	}
	switch {
	case req.URL != "":
		rep.Source = HostRef(req.URL)
	case req.FileName != "":
		rep.Source = req.FileName
	default:
		rep.Source = "inline"
	}

	matcher, err := i.opts.Filter.Compile()
	if err != nil {
		rep.AddFailure(CodeInvalidFilter, "invalid filter: "+err.Error(), model.OwnerInput)
		return rep
	}

	kind := rep.Kind
	if kind == KindAuto {
		if req.URL == "" {
			raw := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.Content), "\ufeff"))
			if subscriptionPath(raw) {
				req.URL = raw
				rep.Source = HostRef(raw)
			}
		}
		if req.URL != "" {
			kind = KindSubscriptionURL
		} else {
			entries, profile, parseErr := parseYAMLEntries([]byte(req.Content))
			if parseErr == nil && len(entries) > 0 {
				rep.Kind, rep.Resolver = KindNativeYAML, profile
				raws, invalid := i.toEntries(entries)
				i.finalize(rep, raws, invalid, matcher)
				return rep
			}
			kind = detectEncodedOrLinks(req.Content)
			if kind == "" {
				rep.AddFailure(CodeContentUnparsable, "content is not a recognizable proxy input", model.OwnerInput)
				return rep
			}
		}
	}
	rep.Kind = kind

	var (
		raws    []rawEntry
		invalid []InvalidEntry
	)
	switch kind {
	case KindSubscriptionURL:
		raws, invalid = i.importURL(ctx, req, rep)
	case KindNativeYAML, KindClashMeta:
		raws, invalid = i.importYAML(req.Content, rep)
	case KindShareLinks, KindBase64File:
		raws, invalid = i.importInline(ctx, kind, req.Content, rep)
	default:
		rep.AddFailure(CodeContentUnparsable, "unknown import kind "+string(kind), model.OwnerInput)
		return rep
	}

	if len(rep.Failures) > 0 && len(raws) == 0 {
		rep.Invalid = invalid
		rep.Recognized = len(invalid)
		return rep
	}
	i.finalize(rep, raws, invalid, matcher)
	return rep
}

// HTTP proxy endpoints have an authority and optionally a label or TLS query.
// A standalone HTTP URL with a resource path points to a subscription document.
func subscriptionPath(raw string) bool {
	if len(raw) < 7 || !strings.EqualFold(raw[:4], "http") || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.Path != "" && u.Path != "/"
}

func (i *Importer) importURL(ctx context.Context, req Request, rep *Report) ([]rawEntry, []InvalidEntry) {
	if i.opts.SubStore != nil {
		converted, trace, subInfo, err := i.opts.SubStore.convertURL(ctx, req.URL)
		rep.SubStore = trace
		if subInfo != nil {
			rep.SubInfo = subInfo
		}
		if err != nil {
			code := CodeSubStoreResponse
			var se *SubStoreError
			if errors.As(err, &se) && se.Code != "" {
				code = se.Code
			}
			rep.AddFailure(code, "Sub-Store conversion failed: "+err.Error(), model.OwnerInput)
			return nil, nil
		}
		raws, invalid, err := i.parseConverted(converted, rep)
		if err != nil {
			rep.AddFailure(CodeOutputFormat, "Sub-Store output is not a proxy document: "+err.Error(), model.OwnerInput)
			return nil, nil
		}
		// Some converters return the subscription's host/path as one HTTP
		// proxy server. Read the actual document before accepting that result.
		if len(raws) == 1 && raws[0].protocol == "http" && strings.Contains(stringField(raws[0].config, "server"), "/") {
			origin := fetchResolverOrigin(ctx, req.URL, i.opts.Fetch)
			if origin.err != nil {
				rep.AddFailure(origin.code, origin.err.Error(), model.OwnerInput)
				return nil, nil
			}
			if rep.SubInfo == nil && origin.subInfo != nil {
				rep.SubInfo = origin.subInfo
			}
			return i.parseAny(string(origin.body), rep)
		}
		originFetched := false
		if rep.Resolver == nil && len(raws) > 0 {
			// Sub-Store usually returns only proxies; the hosts/dns settings
			// live in the original document, so read them from there.
			originFetched = true
			res := fetchResolverOrigin(ctx, req.URL, i.opts.Fetch)
			if res.err != nil {
				rep.Warnings = append(rep.Warnings, SubStoreResolverUnknownWarning)
			} else {
				rep.Resolver = resolverProfileFromText(string(res.body))
				if rep.SubInfo == nil && res.subInfo != nil {
					rep.SubInfo = res.subInfo
				}
			}
		}
		if rep.SubInfo == nil && !originFetched && len(raws) > 0 {
			if info, err := fetchSubInfoHeader(ctx, req.URL, i.opts.Fetch); err == nil && info != nil {
				rep.SubInfo = info
			}
		}
		return raws, invalid
	}

	res := fetchSubscription(ctx, req.URL, i.opts.Fetch)
	if res.err != nil {
		rep.AddFailure(res.code, res.err.Error(), model.OwnerInput)
		return nil, nil
	}
	rep.SubInfo = res.subInfo
	return i.parseAny(string(res.body), rep)
}

func (i *Importer) importYAML(content string, rep *Report) ([]rawEntry, []InvalidEntry) {
	entries, profile, err := parseYAMLEntries([]byte(content))
	if err != nil {
		rep.AddFailure(CodeContentUnparsable, "content is not a Mihomo YAML document: "+err.Error(), model.OwnerInput)
		return nil, nil
	}
	rep.Resolver = profile
	return i.toEntries(entries)
}

func (i *Importer) importInline(ctx context.Context, kind Kind, content string, rep *Report) ([]rawEntry, []InvalidEntry) {
	if i.opts.SubStore != nil && i.opts.SubStore.ConvertContent {
		converted, trace, err := i.opts.SubStore.convertContent(ctx, content)
		rep.SubStore = trace
		if err != nil {
			code := CodeSubStoreResponse
			var se *SubStoreError
			if errors.As(err, &se) && se.Code != "" {
				code = se.Code
			}
			rep.AddFailure(code, "Sub-Store conversion failed: "+err.Error(), model.OwnerInput)
			return nil, nil
		}
		raws, invalid, err := i.parseConverted(converted, rep)
		if err != nil {
			rep.AddFailure(CodeOutputFormat, "Sub-Store output is not a proxy document: "+err.Error(), model.OwnerInput)
			return nil, nil
		}
		if rep.Resolver == nil {
			rep.Resolver = resolverProfileFromText(content)
		}
		return raws, invalid
	}

	text := content
	if kind == KindBase64File {
		decoded, err := decodeBase64Text(content)
		if err != nil {
			rep.AddFailure(CodeContentUnparsable, "base64 file could not be decoded: "+err.Error(), model.OwnerInput)
			return nil, nil
		}
		text = decoded
	}
	return i.parseAny(text, rep)
}

// parseConverted reads the YAML or JSON proxy document returned by Sub-Store.
func (i *Importer) parseConverted(data []byte, rep *Report) ([]rawEntry, []InvalidEntry, error) {
	entries, profile, err := parseYAMLEntries(data)
	if err != nil {
		return nil, nil, err
	}
	rep.Resolver = profile
	raws, invalid := i.toEntries(entries)
	return raws, invalid, nil
}

// parseAny recognizes YAML, base64 and line oriented share links.
func (i *Importer) parseAny(text string, rep *Report) ([]rawEntry, []InvalidEntry) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		rep.AddFailure(CodeEmptyNodeSet, "input is empty", model.OwnerInput)
		return nil, nil
	}
	if entries, profile, err := parseYAMLEntries([]byte(trimmed)); err == nil {
		rep.Resolver = profile
		return i.toEntries(entries)
	}
	if decoded, err := decodeBase64Text(trimmed); err == nil {
		if entries, profile, err := parseYAMLEntries([]byte(decoded)); err == nil {
			rep.Resolver = profile
			return i.toEntries(entries)
		}
		if looksLikeProxyText(decoded) {
			return i.parseLines(decoded)
		}
	}
	if strings.Contains(trimmed, "://") {
		return i.parseLines(trimmed)
	}
	rep.AddFailure(CodeContentUnparsable, "content is not YAML, base64 or a share link list", model.OwnerInput)
	return nil, nil
}

func (i *Importer) parseLines(text string) ([]rawEntry, []InvalidEntry) {
	text = strings.TrimPrefix(text, "\ufeff")
	lines := strings.Split(text, "\n")
	var (
		raws    []rawEntry
		invalid []InvalidEntry
		seq     int
	)
	for n, line := range lines {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		cfg, err := parseShareLink(line)
		if err != nil {
			entry := InvalidEntry{Index: seq, Line: n + 1, Code: CodeContentUnparsable, Message: Redact(err.Error())}
			var ue *UnsupportedError
			if errors.As(err, &ue) {
				entry.Code = CodeProtocolUnsupported
				entry.Protocol = ue.Scheme
			}
			invalid = append(invalid, entry)
			seq++
			continue
		}
		name := stringField(cfg, "name")
		proto := stringField(cfg, "type")
		raws = append(raws, rawEntry{config: cfg, index: seq, line: n + 1, name: name, protocol: proto})
		seq++
	}
	return raws, invalid
}

func (i *Importer) toEntries(entries []yamlEntry) ([]rawEntry, []InvalidEntry) {
	raws := make([]rawEntry, 0, len(entries))
	var invalid []InvalidEntry
	for _, entry := range entries {
		if entry.err != nil {
			invalid = append(invalid, InvalidEntry{
				Index:   entry.index,
				Line:    entry.line,
				Code:    CodeContentUnparsable,
				Message: Redact(entry.err.Error()),
			})
			continue
		}
		cfg := sanitizeProxyMap(entry.config)
		if cfg == nil {
			cfg = map[string]any{}
		}
		name := stringField(cfg, "name")
		proto := stringField(cfg, "type")
		if name == "" {
			name = fmt.Sprintf("%s-%d", defaultString(proto, "node"), entry.index+1)
			cfg["name"] = name
		}
		raws = append(raws, rawEntry{config: cfg, index: entry.index, line: entry.line, name: name, protocol: proto})
	}
	return raws, invalid
}

func (i *Importer) finalize(rep *Report, raws []rawEntry, invalid []InvalidEntry, matcher model.CompiledFilter) {
	rep.Invalid = invalid
	rep.Recognized = len(raws) + len(invalid)

	nameCount := map[string]int{}

	for _, entry := range raws {
		if entry.protocol == "http" && strings.Contains(stringField(entry.config, "server"), "/") {
			rep.Invalid = append(rep.Invalid, InvalidEntry{Index: entry.index, Line: entry.line, Protocol: entry.protocol, Code: CodeContentUnparsable, Message: "HTTP proxy server contains a URL path"})
			continue
		}
		if i.opts.Validator != nil {
			if err := i.opts.Validator.Validate(entry.config); err != nil {
				code := CodeKernelRejected
				var ne *nodes.Error
				if errors.As(err, &ne) && ne.Kind == nodes.ErrorUnsupportedProtocol {
					code = CodeProtocolUnsupported
				}
				rep.Invalid = append(rep.Invalid, InvalidEntry{
					Index:    entry.index,
					Line:     entry.line,
					Name:     entry.name,
					Protocol: entry.protocol,
					Code:     code,
					Message:  Redact(err.Error()),
				})
				continue
			}
		}
		rep.Valid++
		nameCount[entry.name]++
		if nameCount[entry.name] == 2 {
			rep.Duplicates = append(rep.Duplicates, entry.name)
		}
		keep := matcher.MatchNode(entry.name, entry.protocol)
		if !keep && i.opts.OnValidNode == nil {
			continue
		}
		instanceID := fmt.Sprintf("%s-%04d", kindPrefix(rep.Kind), entry.index+1)
		node := model.ProxyNode{
			InstanceID: instanceID,
			Name:       entry.name,
			Protocol:   entry.protocol,
			Server:     stringField(entry.config, "server"),
			Port:       intField(entry.config, "port"),
			Source: model.NodeSource{
				Kind:      rep.Kind.sourceKind(),
				Reference: rep.Source,
				Index:     entry.index,
				Line:      entry.line,
			},
			Config: entry.config,
		}
		if i.opts.OnValidNode != nil {
			i.opts.OnValidNode(node)
		}
		if keep {
			rep.Nodes = append(rep.Nodes, node)
		}
	}

	if len(rep.Duplicates) > 0 {
		sort.Strings(rep.Duplicates)
		rep.Warnings = append(rep.Warnings, fmt.Sprintf("有 %d 组节点同名，已按导入顺序分别保留。", len(rep.Duplicates)))
	}

	// A valid input with no matches is represented by an empty JSON array.
	if rep.Valid > 0 && rep.Nodes == nil {
		rep.Nodes = []model.ProxyNode{}
	}
	rep.Filtered = len(rep.Nodes)

	switch {
	case rep.Valid == 0:
		if len(rep.Failures) == 0 {
			unsupported := 0
			for _, entry := range rep.Invalid {
				if entry.Code == CodeProtocolUnsupported {
					unsupported++
				}
			}
			if unsupported > 0 {
				rep.AddFailure(CodeProtocolUnsupported, fmt.Sprintf("all %d recognized entries use unsupported protocols", unsupported), model.OwnerInput)
			}
			rep.AddFailure(CodeEmptyNodeSet, fmt.Sprintf("no usable nodes: %d recognized, %d invalid", rep.Recognized, len(rep.Invalid)), model.OwnerInput)
		}
	case rep.Filtered == 0:
		rep.AddFailure(CodeFilteredEmpty, fmt.Sprintf("filter removed all %d valid node(s)", rep.Valid), model.OwnerInput)
	}
}

func (k Kind) sourceKind() model.SourceKind {
	switch k {
	case KindSubscriptionURL:
		return model.SourceSubscription
	case KindShareLinks:
		return model.SourceShareLink
	case KindNativeYAML:
		return model.SourceNativeYAML
	case KindBase64File:
		return model.SourceBase64File
	case KindClashMeta:
		return model.SourceClashMeta
	default:
		return model.SourceUnknown
	}
}

func kindPrefix(kind Kind) string {
	switch kind {
	case KindSubscriptionURL:
		return "sub"
	case KindNativeYAML, KindClashMeta:
		return "yaml"
	case KindBase64File:
		return "b64"
	case KindShareLinks:
		return "link"
	default:
		return "node"
	}
}

// detectEncodedOrLinks classifies auto input after native YAML has been ruled out.
func detectEncodedOrLinks(content string) Kind {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return ""
	}
	if decoded, err := decodeBase64Text(trimmed); err == nil {
		if looksLikeProxyText(decoded) {
			return KindBase64File
		}
		if entries, _, err := parseYAMLEntries([]byte(decoded)); err == nil && len(entries) > 0 {
			return KindBase64File
		}
	}
	if strings.Contains(trimmed, "://") {
		return KindShareLinks
	}
	return ""
}

func looksLikeProxyText(text string) bool {
	return strings.Contains(text, "://") || strings.Contains(text, "proxies:")
}

func decodeBase64Text(text string) (string, error) {
	decoded, err := decodeBase64(text)
	if err != nil {
		return "", err
	}
	s := string(decoded)
	for _, r := range s {
		if r == 0 {
			return "", errors.New("decoded content is binary")
		}
	}
	return s, nil
}

// sanitizeProxyMap removes Sub-Store internal bookkeeping fields that are not
// part of the Mihomo proxy schema while keeping every nested transport field.
func sanitizeProxyMap(cfg map[string]any) map[string]any {
	for key := range cfg {
		if key == "id" || strings.HasPrefix(key, "_") {
			delete(cfg, key)
		}
	}
	return cfg
}

func stringField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch value := v.(type) {
	case string:
		return strings.TrimSpace(value)
	default:
		return strings.TrimSpace(fmt.Sprint(value))
	}
}

func intField(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch value := v.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	default:
		return 0
	}
}
