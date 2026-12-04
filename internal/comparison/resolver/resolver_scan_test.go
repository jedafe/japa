package resolver

import (
	"errors"
	"testing"
)

// fetchAllPagesForQuery must scan the whole corpus even when the backing
// store clamps the requested page size below searchScanPageSize — the
// clamp is what a short-page termination check against the nominal size
// would trip on, exiting after page one.
func TestFetchAllPagesForQuery_ClampsAndBoundaries(t *testing.T) {
	t.Parallel()

	// fakeStore simulates a store that clamps limit to 50 (below the scan
	// page size) and serves a corpus of n rows with an accurate total.
	fakeStore := func(n int) func(page, limit int32) ([]int, int64, error) {
		return func(page, limit int32) ([]int, int64, error) {
			if limit > 50 {
				limit = 50
			}
			start := int((page - 1) * limit)
			if start >= n {
				return []int{}, int64(n), nil
			}
			end := start + int(limit)
			if end > n {
				end = n
			}
			rows := make([]int, 0, end-start)
			for i := start; i < end; i++ {
				rows = append(rows, i)
			}
			return rows, int64(n), nil
		}
	}

	for _, n := range []int{0, 1, 50, 100, 250, 300} {
		rows, err := fetchAllPagesForQuery(fakeStore(n))
		if err != nil {
			t.Fatalf("n=%d: %v", n, err)
		}
		if len(rows) != n {
			t.Errorf("n=%d: scanned %d rows, want all %d", n, len(rows), n)
		}
		seen := map[int]bool{}
		for _, r := range rows {
			if seen[r] {
				t.Errorf("n=%d: row %d scanned twice", n, r)
			}
			seen[r] = true
		}
	}

	// Total drifted low (rows inserted after the count) — scan stops at the
	// first page boundary past the stale total rather than chasing the
	// moving corpus forever. Overshoot is bounded by one page: rows already
	// fetched are legitimate corpus rows, so nothing truncates them.
	drifted := func(page, limit int32) ([]int, int64, error) {
		// 1000-row corpus, total claims 150
		start := int((page - 1) * limit)
		if start >= 1000 {
			return []int{}, 150, nil
		}
		end := start + int(limit)
		if end > 1000 {
			end = 1000
		}
		rows := make([]int, 0, end-start)
		for i := start; i < end; i++ {
			rows = append(rows, i)
		}
		return rows, 150, nil
	}
	rows, err := fetchAllPagesForQuery(drifted)
	if err != nil {
		t.Fatalf("drift: %v", err)
	}
	if len(rows) >= 1000 {
		t.Errorf("drifted total: scanned %d rows — total failed to bound the scan", len(rows))
	}
	if len(rows) < 150 {
		t.Errorf("drifted total: scanned %d rows, want at least the 150 the total accounts for", len(rows))
	}

	// Scan budget: a corpus far beyond realistic size stops at maxScanRows
	// exactly — cost stays bounded no matter what the total claims.
	big := fakeStore(100000)
	rows, err = fetchAllPagesForQuery(big)
	if err != nil {
		t.Fatalf("big: %v", err)
	}
	if len(rows) != maxScanRows {
		t.Errorf("budget: scanned %d rows, want exactly maxScanRows %d", len(rows), maxScanRows)
	}

	// Errors propagate.
	failFetch := func(page, limit int32) ([]int, int64, error) {
		return nil, 0, errors.New("boom")
	}
	if _, err := fetchAllPagesForQuery(failFetch); err == nil {
		t.Error("expected error propagation")
	}
}
