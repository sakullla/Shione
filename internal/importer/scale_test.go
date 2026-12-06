package importer

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func BenchmarkImport30000Nodes(b *testing.B) {
	var source strings.Builder
	source.WriteString("proxies:\n")
	for n := range 30000 {
		fmt.Fprintf(&source, "  - {name: HK-%05d, type: socks5, server: 127.0.0.1, port: 1080}\n", n)
	}
	req := Request{Kind: KindAuto, Content: source.String()}
	imp := New(Options{Filter: model.Filter{IncludeRegex: "^HK-.*0$"}})
	b.ReportAllocs()
	for b.Loop() {
		rep := imp.Import(b.Context(), req)
		if rep.Valid != 30000 || rep.Filtered != 3000 {
			b.Fatalf("valid=%d filtered=%d failures=%v", rep.Valid, rep.Filtered, rep.Failures)
		}
	}
}
