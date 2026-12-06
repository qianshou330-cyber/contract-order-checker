package analyzer

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"contract-order-checker/internal/config"
)

// ValueAddedOrder represents one matched weekend/holiday 20:05 or 21:05 order (all products included).
type ValueAddedOrder struct {
	PageNum    int     `json:"page_num"`
	OrderID    string  `json:"order_id,omitempty"`
	Account    string  `json:"account"`
	Product    string  `json:"product"`
	EndTime    string  `json:"end_time"`
	SlotMinute string  `json:"slot_minute"` // "20:05" | "21:05"
	Amount     float64 `json:"amount"`
	AmountText string  `json:"amount_text"`
}

// ValueAddedMember summarizes one member's matched value-added orders for the target day.
type ValueAddedMember struct {
	Account         string            `json:"account"`
	Note            string            `json:"note,omitempty"`
	OrderCount      int               `json:"order_count"`
	TotalAmount     float64           `json:"total_amount"`
	TotalAmountText string            `json:"total_amount_text"`
	Slot2005Count   int               `json:"slot_2005_count"`
	Slot2005Amount  float64           `json:"slot_2005_amount"`
	Slot2105Count   int               `json:"slot_2105_count"`
	Slot2105Amount  float64           `json:"slot_2105_amount"`
	SimpleLine      string            `json:"simple_line"`
	DetailLine      string            `json:"detail_line"`
	Orders          []ValueAddedOrder `json:"orders"`
}

// ValueAddedDataset holds all matched value-added orders for one target date (default: today).
type ValueAddedDataset struct {
	TargetDate      string                      `json:"target_date"`
	DateInfo        DateHolidayInfo             `json:"date_info"`
	AllowNonHoliday bool                        `json:"allow_non_holiday"`
	TotalRawScanned int                         `json:"total_raw_scanned"`
	TodayRowsCount  int                         `json:"today_rows_count"`
	MatchedOrders   int                         `json:"matched_orders"`
	UniqueMembers   int                         `json:"unique_members"`
	TotalAmount     float64                     `json:"total_amount"`
	TotalAmountText string                      `json:"total_amount_text"`
	Slot2005Orders  int                         `json:"slot_2005_orders"`
	Slot2005Amount  float64                     `json:"slot_2005_amount"`
	Slot2105Orders  int                         `json:"slot_2105_orders"`
	Slot2105Amount  float64                     `json:"slot_2105_amount"`
	Members         map[string]ValueAddedMember `json:"members"`
	RankedMembers   []ValueAddedMember          `json:"ranked_members"`
}

// ValueAddedAuditReport compares actual value-added order participants against the pasted eligible whitelist.
// Unauthorized = (Actual Value-Added Orders) - (Pasted Whitelist) = 偷跟增值订单人群!
type ValueAddedAuditReport struct {
	TargetDate              string             `json:"target_date"`
	DateInfo                DateHolidayInfo    `json:"date_info"`
	WhitelistInputRaw       int                `json:"whitelist_input_raw"`
	WhitelistUniqueCount    int                `json:"whitelist_unique_count"`
	WhitelistDuplicates     []DuplicateInput   `json:"whitelist_duplicates"`
	TotalMatchedOrders      int                `json:"total_matched_orders"`
	TotalMatchedMembers     int                `json:"total_matched_members"`
	TotalMatchedAmount      float64            `json:"total_matched_amount"`
	TotalMatchedAmountText  string             `json:"total_matched_amount_text"`
	UnauthorizedCount       int                `json:"unauthorized_count"`
	UnauthorizedOrderCount  int                `json:"unauthorized_order_count"`
	UnauthorizedTotalAmount float64            `json:"unauthorized_total_amount"`
	UnauthorizedAmountText  string             `json:"unauthorized_amount_text"`
	Unauthorized            []ValueAddedMember `json:"unauthorized"`     // 偷跟人群
	Authorized              []ValueAddedMember `json:"authorized"`       // 白名单合规已跟
	WhitelistUnused         []PasteEntry       `json:"whitelist_unused"` // 白名单未跟
	CopyStealersSimple      string             `json:"copy_stealers_simple"`
	CopyStealersAccounts    string             `json:"copy_stealers_accounts"`
	CopyStealersDetail      string             `json:"copy_stealers_detail"`
}

var (
	datePartRe   = regexp.MustCompile(`(\d{4})[-/](\d{1,2})[-/](\d{1,2})`)
	hourMinuteRe = regexp.MustCompile(`(?:^|[\sT])(\d{1,2}):(\d{2})(?::\d{2})?(?:$|\.\d+|\s|Z|[+-]\d)`)
	amountNumRe  = regexp.MustCompile(`-?\d+(?:\.\d+)?`)
)

// ExtractDatePart extracts normalized YYYY-MM-DD from a datetime string.
func ExtractDatePart(raw string) string {
	m := datePartRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 4 {
		return ""
	}
	y := m[1]
	mo := m[2]
	if len(mo) == 1 {
		mo = "0" + mo
	}
	d := m[3]
	if len(d) == 1 {
		d = "0" + d
	}
	return y + "-" + mo + "-" + d
}

// ExtractHourMinute extracts normalized HH:MM from a datetime string (e.g. "2026-12-05 20:05:17" -> "20:05").
func ExtractHourMinute(raw string) string {
	m := hourMinuteRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) != 3 {
		return ""
	}
	h := m[1]
	if len(h) == 1 {
		h = "0" + h
	}
	return h + ":" + m[2]
}

// ParseAmount parses a numeric amount string such as "15,191.12", "¥1888", or "15191.12".
func ParseAmount(raw string) float64 {
	s := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	if s == "" {
		return 0
	}
	m := amountNumRe.FindString(s)
	if m == "" {
		return 0
	}
	v, err := strconv.ParseFloat(m, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return round2(v)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// FormatAmount formats a float amount cleanly to 2 decimal places.
func FormatAmount(v float64) string {
	return fmt.Sprintf("%.2f", round2(v))
}

// FilterValueAddedOrders filters raw orders for a specific targetDate (defaults to today):
// - Target date must be Saturday, Sunday, or a Chinese statutory/custom holiday (unless allowNonHoliday=true)
// - EndTime HH:MM must match cfg.ValueAddedEndMinutes (default "20:05", "21:05", matching full :00~:59 minute)
// - ALL products are included (BTC/ETH/DOGE are NOT excluded!)
// - Aggregates 交易金额 (Amount) per member account.
func FilterValueAddedOrders(rows []RawOrderRow, targetDate string, cfg config.Config, allowNonHoliday bool) ValueAddedDataset {
	cfg.Normalize()
	targetDate = strings.TrimSpace(targetDate)
	if targetDate == "" {
		targetDate = time.Now().Format("2006-01-02")
	} else if d := ExtractDatePart(targetDate); d != "" {
		targetDate = d
	}

	dateInfo := CheckValueAddedDate(targetDate, cfg.CustomHolidays)
	ds := ValueAddedDataset{
		TargetDate:      targetDate,
		DateInfo:        dateInfo,
		AllowNonHoliday: allowNonHoliday,
		TotalRawScanned: len(rows),
		Members:         make(map[string]ValueAddedMember),
		RankedMembers:   []ValueAddedMember{},
	}

	if !dateInfo.Eligible && !allowNonHoliday {
		ds.TotalAmountText = "0.00"
		return ds
	}

	targetMinutes := make(map[string]bool, len(cfg.ValueAddedEndMinutes))
	for _, hm := range cfg.ValueAddedEndMinutes {
		norm := ExtractHourMinute(hm)
		if norm == "" {
			norm = strings.TrimSpace(hm)
		}
		if norm != "" {
			targetMinutes[norm] = true
		}
	}

	seenOrderID := make(map[string]bool)
	for _, row := range rows {
		oid := strings.TrimSpace(row.OrderID)
		if oid != "" {
			if seenOrderID[oid] {
				continue
			}
			seenOrderID[oid] = true
		}

		rowDate := ExtractDatePart(row.EndTime)
		if rowDate != targetDate {
			continue
		}
		ds.TodayRowsCount++

		hm := ExtractHourMinute(row.EndTime)
		if !targetMinutes[hm] {
			continue
		}

		acc := CleanAccount(row.Account)
		if acc == "" {
			continue
		}

		amt := ParseAmount(row.Amount)
		vo := ValueAddedOrder{
			PageNum:    row.PageNum,
			OrderID:    oid,
			Account:    acc,
			Product:    strings.TrimSpace(row.Product),
			EndTime:    strings.TrimSpace(row.EndTime),
			SlotMinute: hm,
			Amount:     amt,
			AmountText: FormatAmount(amt),
		}

		m := ds.Members[acc]
		m.Account = acc
		m.OrderCount++
		m.TotalAmount = round2(m.TotalAmount + amt)
		switch hm {
		case "20:05":
			m.Slot2005Count++
			m.Slot2005Amount = round2(m.Slot2005Amount + amt)
			ds.Slot2005Orders++
			ds.Slot2005Amount = round2(ds.Slot2005Amount + amt)
		case "21:05":
			m.Slot2105Count++
			m.Slot2105Amount = round2(m.Slot2105Amount + amt)
			ds.Slot2105Orders++
			ds.Slot2105Amount = round2(ds.Slot2105Amount + amt)
		}
		m.Orders = append(m.Orders, vo)
		ds.Members[acc] = m

		ds.MatchedOrders++
		ds.TotalAmount = round2(ds.TotalAmount + amt)
	}

	ds.UniqueMembers = len(ds.Members)
	ds.TotalAmountText = FormatAmount(ds.TotalAmount)

	ranked := make([]ValueAddedMember, 0, len(ds.Members))
	for acc, m := range ds.Members {
		sort.Slice(m.Orders, func(i, j int) bool {
			return m.Orders[i].EndTime > m.Orders[j].EndTime
		})
		m.TotalAmountText = FormatAmount(m.TotalAmount)
		m.SimpleLine = fmt.Sprintf("%s，偷跟金额：%s（%d笔）", m.Account, m.TotalAmountText, m.OrderCount)
		m.DetailLine = buildValueAddedDetailLine(m, "偷跟金额")
		ds.Members[acc] = m
		ranked = append(ranked, m)
	}
	sortValueAddedMembers(ranked, "amount_desc")
	ds.RankedMembers = ranked
	return ds
}

func buildValueAddedDetailLine(m ValueAddedMember, amountLabel string) string {
	parts := make([]string, 0, 2)
	if m.Slot2005Count > 0 {
		parts = append(parts, fmt.Sprintf("20:05: %d笔/%s", m.Slot2005Count, FormatAmount(m.Slot2005Amount)))
	}
	if m.Slot2105Count > 0 {
		parts = append(parts, fmt.Sprintf("21:05: %d笔/%s", m.Slot2105Count, FormatAmount(m.Slot2105Amount)))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("%s，%s：%s（%d笔）", m.Account, amountLabel, m.TotalAmountText, m.OrderCount)
	}
	return fmt.Sprintf("%s，%s：%s，共%d笔（%s）", m.Account, amountLabel, m.TotalAmountText, m.OrderCount, strings.Join(parts, "｜"))
}

func sortValueAddedMembers(list []ValueAddedMember, sortBy string) {
	sort.Slice(list, func(i, j int) bool {
		if sortBy == "count_desc" {
			if list[i].OrderCount != list[j].OrderCount {
				return list[i].OrderCount > list[j].OrderCount
			}
			if list[i].TotalAmount != list[j].TotalAmount {
				return list[i].TotalAmount > list[j].TotalAmount
			}
			return list[i].Account < list[j].Account
		}
		// Default: amount_desc (highest unauthorized amount at top!)
		if list[i].TotalAmount != list[j].TotalAmount {
			return list[i].TotalAmount > list[j].TotalAmount
		}
		if list[i].OrderCount != list[j].OrderCount {
			return list[i].OrderCount > list[j].OrderCount
		}
		return list[i].Account < list[j].Account
	})
}

// AuditValueAddedWhitelist computes unauthorized "偷跟" members = (all value-added orders) - (pasted eligible whitelist).
func AuditValueAddedWhitelist(rawWhitelist string, ds ValueAddedDataset, smartExtract bool, sortBy string) ValueAddedAuditReport {
	entries, dups, totalRaw := ParsePastedAccounts(rawWhitelist, smartExtract)

	whitelistMap := make(map[string]PasteEntry, len(entries))
	for _, e := range entries {
		whitelistMap[e.Account] = e
	}

	rep := ValueAddedAuditReport{
		TargetDate:             ds.TargetDate,
		DateInfo:               ds.DateInfo,
		WhitelistInputRaw:      totalRaw,
		WhitelistUniqueCount:   len(entries),
		WhitelistDuplicates:    dups,
		TotalMatchedOrders:     ds.MatchedOrders,
		TotalMatchedMembers:    ds.UniqueMembers,
		TotalMatchedAmount:     ds.TotalAmount,
		TotalMatchedAmountText: ds.TotalAmountText,
		Unauthorized:           make([]ValueAddedMember, 0),
		Authorized:             make([]ValueAddedMember, 0),
		WhitelistUnused:        make([]PasteEntry, 0),
	}

	for _, m := range ds.RankedMembers {
		if wl, ok := whitelistMap[m.Account]; ok {
			mCopy := m
			mCopy.Note = wl.Note
			mCopy.SimpleLine = fmt.Sprintf("%s，合规跟单金额：%s（%d笔）", mCopy.Account, mCopy.TotalAmountText, mCopy.OrderCount)
			mCopy.DetailLine = buildValueAddedDetailLine(mCopy, "合规跟单金额")
			rep.Authorized = append(rep.Authorized, mCopy)
		} else {
			mCopy := m
			mCopy.SimpleLine = fmt.Sprintf("%s，偷跟金额：%s（%d笔）", mCopy.Account, mCopy.TotalAmountText, mCopy.OrderCount)
			mCopy.DetailLine = buildValueAddedDetailLine(mCopy, "偷跟金额")
			rep.Unauthorized = append(rep.Unauthorized, mCopy)
			rep.UnauthorizedOrderCount += mCopy.OrderCount
			rep.UnauthorizedTotalAmount = round2(rep.UnauthorizedTotalAmount + mCopy.TotalAmount)
		}
	}

	for _, e := range entries {
		if _, ordered := ds.Members[e.Account]; !ordered {
			rep.WhitelistUnused = append(rep.WhitelistUnused, e)
		}
	}

	sortValueAddedMembers(rep.Unauthorized, sortBy)
	sortValueAddedMembers(rep.Authorized, sortBy)

	rep.UnauthorizedCount = len(rep.Unauthorized)
	rep.UnauthorizedAmountText = FormatAmount(rep.UnauthorizedTotalAmount)

	var simpleLines, accLines, detailLines []string
	for _, u := range rep.Unauthorized {
		simpleLines = append(simpleLines, u.SimpleLine)
		accLines = append(accLines, u.Account)
		detailLines = append(detailLines, u.DetailLine)
	}
	rep.CopyStealersSimple = strings.Join(simpleLines, "\n")
	rep.CopyStealersAccounts = strings.Join(accLines, "\n")
	rep.CopyStealersDetail = strings.Join(detailLines, "\n")
	return rep
}

// ExportValueAddedCSV exports the stealer audit results as a Windows Excel-compatible UTF-8 BOM CSV.
func ExportValueAddedCSV(rep ValueAddedAuditReport) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)
	header := []string{
		"核查日期", "分类", "会员账号", "备注", "总金额(交易金额)", "订单笔数",
		"20:05笔数", "20:05金额", "21:05笔数", "21:05金额", "格式化摘要", "逐笔订单明细",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	writeMembers := func(cat string, list []ValueAddedMember) error {
		for _, m := range list {
			details := make([]string, 0, len(m.Orders))
			for _, o := range m.Orders {
				details = append(details, fmt.Sprintf("%s|%s|金额:%s", o.EndTime, o.Product, o.AmountText))
			}
			row := []string{
				rep.TargetDate,
				cat,
				m.Account,
				m.Note,
				m.TotalAmountText,
				strconv.Itoa(m.OrderCount),
				strconv.Itoa(m.Slot2005Count),
				FormatAmount(m.Slot2005Amount),
				strconv.Itoa(m.Slot2105Count),
				FormatAmount(m.Slot2105Amount),
				m.SimpleLine,
				strings.Join(details, "; "),
			}
			if err := w.Write(row); err != nil {
				return err
			}
		}
		return nil
	}

	if err := writeMembers("偷跟增值订单(不在白名单)", rep.Unauthorized); err != nil {
		return nil, err
	}
	if err := writeMembers("白名单合规已跟", rep.Authorized); err != nil {
		return nil, err
	}
	for _, u := range rep.WhitelistUnused {
		row := []string{rep.TargetDate, "白名单未下单", u.Account, u.Note, "0.00", "0", "0", "0.00", "0", "0.00", u.Account + "，未下单", ""}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
