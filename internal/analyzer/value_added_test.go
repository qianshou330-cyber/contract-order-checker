package analyzer

import (
	"bytes"
	"strings"
	"testing"

	"contract-order-checker/internal/config"
)

func TestCheckValueAddedDate_WeekendsAndOfficialHolidays(t *testing.T) {
	// Saturday 2026-12-05
	sat := CheckValueAddedDate("2026-12-05", nil)
	if !sat.Eligible || !sat.IsWeekend || sat.WeekdayName != "周六" {
		t.Fatalf("expected 2026-12-05 Saturday eligible, got %+v", sat)
	}

	// Sunday 2026-12-06
	sun := CheckValueAddedDate("2026-12-06", nil)
	if !sun.Eligible || !sun.IsWeekend || sun.WeekdayName != "周日" {
		t.Fatalf("expected 2026-12-06 Sunday eligible, got %+v", sun)
	}

	// Weekday statutory holiday: Thursday 2026-10-01 National Day
	nat := CheckValueAddedDate("2026-10-01", nil)
	if !nat.Eligible || !nat.IsHoliday || nat.HolidayName != "国庆节" {
		t.Fatalf("expected 2026-10-01 National Day eligible, got %+v", nat)
	}

	// 2027 statutory holiday: Wednesday 2027-06-09 Dragon Boat Festival
	db27 := CheckValueAddedDate("2027-06-09", nil)
	if !db27.Eligible || !db27.IsHoliday || db27.HolidayName != "端午节" {
		t.Fatalf("expected 2027-06-09 Dragon Boat eligible, got %+v", db27)
	}

	// Regular weekday: Monday 2026-12-07
	mon := CheckValueAddedDate("2026-12-07", nil)
	if mon.Eligible {
		t.Fatalf("expected regular Monday 2026-12-07 NOT eligible, got %+v", mon)
	}

	// Custom holiday override on Monday 2026-12-07
	custom := CheckValueAddedDate("2026-12-07", []string{"2026-12-07"})
	if !custom.Eligible || !custom.IsHoliday {
		t.Fatalf("expected custom holiday 2026-12-07 eligible, got %+v", custom)
	}
}

func TestValueAddedFilterAndStealerAudit(t *testing.T) {
	cfg := config.Default()

	// Target day: Saturday 2026-12-05
	rows := []RawOrderRow{
		// Eligible whitelist member 13800138001 -> BTC at 20:05:15 (MUST be included, no product exclusion!)
		{PageNum: 1, Account: "13800138001", Product: "BTC", EndTime: "2026-12-05 20:05:15", Amount: "15,191.12"},
		// Stealer 13800138009 -> 2 orders (20:05:00 ETH + 21:05:59 DOGE) -> total 20443.63
		{PageNum: 1, Account: "1380013\n8009", Product: "ETH", EndTime: "2026-12-05 20:05:00", Amount: "1888"},
		{PageNum: 1, Account: "13800138009", Product: "DOGE", EndTime: "2026-12-05 21:05:59", Amount: "18555.63"},
		// Stealer 13800138008 -> 1 order at 21:05:15 XAU -> 42502.53 (highest amount, should sort first!)
		{PageNum: 2, Account: "13800138008", Product: "XAU", EndTime: "2026-12-05 21:05:15", Amount: "42502.53"},
		// Non-matching minutes on same day (20:04:59, 20:06:00, 19:10:15) -> must be ignored
		{PageNum: 2, Account: "13800138007", Product: "BTC", EndTime: "2026-12-05 20:04:59", Amount: "9999"},
		{PageNum: 2, Account: "13800138007", Product: "BTC", EndTime: "2026-12-05 20:06:00", Amount: "9999"},
		{PageNum: 2, Account: "13800138007", Product: "XAU", EndTime: "2026-12-05 19:10:15", Amount: "9999"},
		// Previous day 2026-12-04 at 20:05:15 -> must be ignored (today only!)
		{PageNum: 3, Account: "13800138006", Product: "BTC", EndTime: "2026-12-04 20:05:15", Amount: "8888"},
	}

	ds := FilterValueAddedOrders(rows, "2026-12-05", cfg, false)
	if ds.MatchedOrders != 4 || ds.UniqueMembers != 3 {
		t.Fatalf("expected 4 matched orders across 3 members, got orders=%d members=%d", ds.MatchedOrders, ds.UniqueMembers)
	}
	if ds.TotalAmountText != "78137.28" {
		t.Fatalf("expected total matched amount 78137.28, got %s", ds.TotalAmountText)
	}

	// Whitelist has 13800138001 (ordered) and 13800138002 (did not order)
	whitelist := "张三 13800138001\n13800138002\n"
	rep := AuditValueAddedWhitelist(whitelist, ds, true, "amount_desc")

	if rep.UnauthorizedCount != 2 || rep.UnauthorizedOrderCount != 3 || rep.UnauthorizedAmountText != "62946.16" {
		t.Fatalf("unexpected unauthorized summary: count=%d orders=%d amount=%s",
			rep.UnauthorizedCount, rep.UnauthorizedOrderCount, rep.UnauthorizedAmountText)
	}
	// Sorted by amount descending: 13800138008 (42502.53) first, then 13800138009 (20443.63)
	if rep.Unauthorized[0].Account != "13800138008" || rep.Unauthorized[0].TotalAmountText != "42502.53" {
		t.Fatalf("unexpected top stealer: %+v", rep.Unauthorized[0])
	}
	if rep.Unauthorized[1].Account != "13800138009" || rep.Unauthorized[1].TotalAmountText != "20443.63" || rep.Unauthorized[1].OrderCount != 2 {
		t.Fatalf("unexpected second stealer: %+v", rep.Unauthorized[1])
	}
	if len(rep.Authorized) != 1 || rep.Authorized[0].Account != "13800138001" || rep.Authorized[0].Note != "张三" {
		t.Fatalf("unexpected authorized group: %+v", rep.Authorized)
	}
	if len(rep.WhitelistUnused) != 1 || rep.WhitelistUnused[0].Account != "13800138002" {
		t.Fatalf("unexpected unused whitelist: %+v", rep.WhitelistUnused)
	}

	// Verify CSV export with UTF-8 BOM
	csvBytes, err := ExportValueAddedCSV(rep)
	if err != nil {
		t.Fatalf("ExportValueAddedCSV failed: %v", err)
	}
	if !bytes.HasPrefix(csvBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("CSV missing UTF-8 BOM")
	}
	if !strings.Contains(string(csvBytes), "13800138008，偷跟金额：42502.53（1笔）") {
		t.Fatalf("CSV missing stealer formatted line")
	}

	// Non-holiday Monday should return 0 orders unless allowNonHoliday=true
	monDS := FilterValueAddedOrders(rows, "2026-12-07", cfg, false)
	if monDS.DateInfo.Eligible || monDS.MatchedOrders != 0 {
		t.Fatalf("expected non-holiday Monday to return 0 matched orders, got %+v", monDS)
	}
}
