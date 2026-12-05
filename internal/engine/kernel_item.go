package engine

import (
	"context"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// kernelItem reports the compiled-in kernel identity (a backend fact). The
// text is the compact "mihomo v1.19.34" form used by reports; the full
// identity (core version, module version) is kept in Message.
func kernelItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	_ = ctx
	v := KernelVersion()
	m := okText(r.base(item), CompactKernelVersion(v))
	m.Message = v.String()
	return m
}

// CompactKernelVersion formats a kernel identity as "<name> <version>", e.g.
// "mihomo v1.19.34". The Go module version is preferred because it is the
// pinned upstream release; the core constant is the fallback.
func CompactKernelVersion(v model.KernelVersion) string {
	name := strings.TrimSpace(v.Name)
	if name == "" {
		name = "mihomo"
	}
	version := strings.TrimSpace(v.ModuleVersion)
	if version == "" || version == "(devel)" {
		version = strings.TrimSpace(v.CoreVersion)
	}
	if version == "" {
		return name
	}
	if version[0] >= '0' && version[0] <= '9' {
		version = "v" + version
	}
	return name + " " + version
}
