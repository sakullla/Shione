package telegram

import (
	"fmt"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

func TestPaginateBackendsAndPagerRow(t *testing.T) {
	list := make([]control.BackendView, 250)
	for i := range list {
		list[i] = control.BackendView{
			ID:    fmt.Sprintf("node-%03d", i+1),
			Name:  fmt.Sprintf("Node %03d", i+1),
			State: model.BackendOnline,
		}
	}

	slice, cur, total := paginateBackends(list, 0)
	if cur != 0 || total != 16 || len(slice) != backendsPerPage || slice[0].ID != "node-001" {
		t.Fatalf("page 0: cur=%d total=%d len=%d first=%q", cur, total, len(slice), slice[0].ID)
	}
	nav0 := backendPagerRow(cur, total, "backends", "")
	if len(nav0) != 1 || nav0[0].label != lblNextPage || nav0[0].value != "1" {
		t.Fatalf("page 0 nav = %+v", nav0)
	}

	sliceMid, curMid, _ := paginateBackends(list, 5)
	if curMid != 5 || len(sliceMid) != backendsPerPage || sliceMid[0].ID != "node-081" {
		t.Fatalf("page 5: cur=%d len=%d first=%q", curMid, len(sliceMid), sliceMid[0].ID)
	}
	navMid := backendPagerRow(curMid, total, "inv-pick-page", "inv1")
	if len(navMid) != 2 || navMid[0].value != "inv1|4" || navMid[1].value != "inv1|6" {
		t.Fatalf("page 5 nav = %+v", navMid)
	}

	sliceLast, curLast, _ := paginateBackends(list, 999)
	if curLast != 15 || len(sliceLast) != 10 || sliceLast[len(sliceLast)-1].ID != "node-250" {
		t.Fatalf("last page: cur=%d len=%d last=%q", curLast, len(sliceLast), sliceLast[len(sliceLast)-1].ID)
	}
	navLast := backendPagerRow(curLast, total, "gs-backends", "src1")
	if len(navLast) != 1 || navLast[0].label != lblPrevPage || navLast[0].value != "src1|14" {
		t.Fatalf("last page nav = %+v", navLast)
	}

	// Small lists (<= backendsPerPage) produce no pager row.
	small := list[:backendsPerPage]
	_, smallCur, smallTotal := paginateBackends(small, 0)
	if smallCur != 0 || smallTotal != 1 || len(backendPagerRow(smallCur, smallTotal, "backends", "")) != 0 {
		t.Fatalf("small list should not paginate: cur=%d total=%d", smallCur, smallTotal)
	}
}
