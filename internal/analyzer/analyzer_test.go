package analyzer

import (
	"bytes"
	"strings"
	"testing"

	"contract-order-checker/internal/config"
)

func TestFilterAndAggregateRules(t *testing.T) {
	cfg := config.Default()

	rows := []RawOrderRow{
		// Excluded products (various casings & suffixes)
		{MonthLabel: "本月", PageNum: 1, Account: "13800138001", Product: "BTC", EndTime: "2026-12-05 19:10:15"},
		{MonthLabel: "本月", PageNum: 1, Account: "13800138001", Product: "eth/usdt", EndTime: "2026-12-05 13:10:15"},
		{MonthLabel: "上月", PageNum: 1, Account: "13800138001", Product: "DOGE合约", EndTime: "2026-11-28 19:10:15"},

		// Non-matching end times (off by 1 second or different minutes)
		{MonthLabel: "本月", PageNum: 1, Account: "13800138001", Product: "XAU", EndTime: "2026-12-05 13:10:14"},
		{MonthLabel: "本月", PageNum: 1, Account: "13800138001", Product: "XAU", EndTime: "2026-12-05 13:10:16"},
		{MonthLabel: "本月", PageNum: 1, Account: "13800138001", Product: "XAU", EndTime: "2026-12-05 19:10:00"},

		// Wrapped account cell from ElementUI narrow column + duplicate same-slot orders (MUST count as 2!)
		{MonthLabel: "本月", PageNum: 1, Account: "1380013\n8001", Product: "XAU", EndTime: "2026-12-05 13:10:15"},
		{MonthLabel: "本月", PageNum: 1, Account: "1380013 8001", Product: "USOIL", EndTime: "2026-12-05 13:10:15"},
		{MonthLabel: "上月", PageNum: 2, Account: "13800138001", Product: "XAG", EndTime: "2026-11-20 19:10:15"},

		// Duplicate OrderID across pagination overlap MUST be deduplicated
		{MonthLabel: "本月", PageNum: 1, OrderID: "ORD-999", Account: "13800138002", Product: "XAU", EndTime: "2026-12-04 19:10:15"},
		{MonthLabel: "本月", PageNum: 2, OrderID: "ORD-999", Account: "13800138002", Product: "XAU", EndTime: "2026-12-04 19:10:15"},
	}

	ds := FilterAndAggregate(rows, cfg, 2, 2)

	if ds.ExcludedProductRows != 3 {
		t.Fatalf("expected 3 excluded product rows, got %d", ds.ExcludedProductRows)
	}
	if ds.ExcludedTimeRows != 3 {
		t.Fatalf("expected 3 excluded time rows, got %d", ds.ExcludedTimeRows)
	}
	if ds.DuplicateOrderIDs != 1 {
		t.Fatalf("expected 1 duplicate order id, got %d", ds.DuplicateOrderIDs)
	}
	if ds.TotalValidRows != 4 {
		t.Fatalf("expected 4 valid rows total, got %d", ds.TotalValidRows)
	}

	m1 := ds.Members["13800138001"]
	if m1.TotalCount != 3 || m1.ThisMonthCount != 2 || m1.LastMonthCount != 1 {
		t.Fatalf("unexpected counts for 13800138001: %+v", m1)
	}

	m2 := ds.Members["13800138002"]
	if m2.TotalCount != 1 {
		t.Fatalf("expected 1 deduplicated order for 13800138002, got %d", m2.TotalCount)
	}
}

func TestAnalyzePastedAccountsAndCSV(t *testing.T) {
	cfg := config.Default()
	var rows []RawOrderRow
	// 13800138001 -> 11 orders (over)
	for i := 0; i < 6; i++ {
		rows = append(rows, RawOrderRow{MonthLabel: "本月", Account: "13800138001", Product: "XAU", EndTime: "2026-12-01 13:10:15"})
	}
	for i := 0; i < 5; i++ {
		rows = append(rows, RawOrderRow{MonthLabel: "上月", Account: "13800138001", Product: "XAG", EndTime: "2026-11-15 19:10:15"})
	}
	// 13800138002 -> 10 orders (full)
	for i := 0; i < 10; i++ {
		rows = append(rows, RawOrderRow{MonthLabel: "本月", Account: "13800138002", Product: "USOIL", EndTime: "2026-12-02 19:10:15"})
	}
	// 13800138003 -> 7 orders (under)
	for i := 0; i < 7; i++ {
		rows = append(rows, RawOrderRow{MonthLabel: "上月", Account: "13800138003", Product: "XAU", EndTime: "2026-11-10 13:10:15"})
	}

	ds := FilterAndAggregate(rows, cfg, 1, 1)

	pasted := `
张三 13800138001
13800138002
13800138003
13800138004
13800138001
`
	rep := AnalyzePastedAccounts(pasted, ds, 10, true, "group_desc")

	if rep.TotalInputUnique != 4 || rep.TotalInputRaw != 5 {
		t.Fatalf("unexpected input counts: unique=%d raw=%d", rep.TotalInputUnique, rep.TotalInputRaw)
	}
	if len(rep.Duplicates) != 1 || rep.Duplicates[0].Account != "13800138001" || rep.Duplicates[0].Times != 2 {
		t.Fatalf("expected 1 duplicate for 13800138001, got %+v", rep.Duplicates)
	}
	if len(rep.Over) != 1 || rep.Over[0].SimpleLine != "13800138001，可跟10，已跟11" || rep.Over[0].Note != "张三" {
		t.Fatalf("unexpected over group: %+v", rep.Over)
	}
	if len(rep.Full) != 1 || rep.Full[0].SimpleLine != "13800138002，可跟10，已跟10" {
		t.Fatalf("unexpected full group: %+v", rep.Full)
	}
	if len(rep.Under) != 1 || rep.Under[0].SimpleLine != "13800138003，可跟10，已跟7" {
		t.Fatalf("unexpected under group: %+v", rep.Under)
	}
	if len(rep.Zero) != 1 || rep.Zero[0].SimpleLine != "13800138004，可跟10，已跟0" {
		t.Fatalf("unexpected zero group: %+v", rep.Zero)
	}

	csvBytes, err := ExportCSV(rep)
	if err != nil {
		t.Fatalf("ExportCSV failed: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("CSV missing UTF-8 BOM")
	}
	if !strings.Contains(string(csvBytes), "13800138003，可跟10，已跟7") {
		t.Fatalf("CSV missing formatted output line")
	}
}
