package analyzer

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"contract-order-checker/internal/config"
)

// RawOrderRow represents a single raw table row scraped from the admin backend.
type RawOrderRow struct {
	MonthLabel string `json:"month_label"`
	PageNum    int    `json:"page_num"`
	OrderID    string `json:"order_id,omitempty"`
	Account    string `json:"account"`
	Product    string `json:"product"`
	EndTime    string `json:"end_time"`
	Amount     string `json:"amount,omitempty"`
}

// ValidOrder represents a filtered order that matched target end times and was not excluded.
type ValidOrder struct {
	MonthLabel string `json:"month_label"`
	PageNum    int    `json:"page_num"`
	OrderID    string `json:"order_id,omitempty"`
	Account    string `json:"account"`
	Product    string `json:"product"`
	EndTime    string `json:"end_time"`
	TimeOfDay  string `json:"time_of_day"`
}

// MemberSummary stores aggregated counts and order details for one member account.
type MemberSummary struct {
	Account        string       `json:"account"`
	TotalCount     int          `json:"total_count"`
	ThisMonthCount int          `json:"this_month_count"`
	LastMonthCount int          `json:"last_month_count"`
	Orders         []ValidOrder `json:"orders"`
}

// ScrapeDataset holds the complete filtered dataset and telemetry from a scrape run.
type ScrapeDataset struct {
	ScrapedAt             time.Time                `json:"scraped_at"`
	ThisMonthLabel        string                   `json:"this_month_label"`
	LastMonthLabel        string                   `json:"last_month_label"`
	ThisMonthPages        int                      `json:"this_month_pages"`
	LastMonthPages        int                      `json:"last_month_pages"`
	ThisMonthRawRows      int                      `json:"this_month_raw_rows"`
	LastMonthRawRows      int                      `json:"last_month_raw_rows"`
	TotalRawRows          int                      `json:"total_raw_rows"`
	DuplicateOrderIDs     int                      `json:"duplicate_order_ids"`
	ExcludedProductRows   int                      `json:"excluded_product_rows"`
	ExcludedProductsFound []string                 `json:"excluded_products_found"`
	ExcludedTimeRows      int                      `json:"excluded_time_rows"`
	EmptyAccountRows      int                      `json:"empty_account_rows"`
	ThisMonthValidRows    int                      `json:"this_month_valid_rows"`
	LastMonthValidRows    int                      `json:"last_month_valid_rows"`
	TotalValidRows        int                      `json:"total_valid_rows"`
	UniqueMembers         int                      `json:"unique_members"`
	ValidProductsFound    []string                 `json:"valid_products_found"`
	Members               map[string]MemberSummary `json:"members"`
	RankedMembers         []MemberSummary          `json:"ranked_members"`
}

var timeOfDayRe = regexp.MustCompile(`(?:^|[\sT])(\d{1,2}:\d{2}:\d{2})(?:$|\.\d+|\s|Z|[+-]\d)`)

// CleanAccount removes all internal whitespace/newlines from wrapped table cells (e.g. "1380013\n8001" -> "13800138001").
func CleanAccount(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsSpace(r) || r == '\u200b' || r == '\ufeff' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ExtractTimeOfDay extracts HH:MM:SS from a datetime string.
func ExtractTimeOfDay(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	m := timeOfDayRe.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	t := m[1]
	// Normalize H:MM:SS -> 0H:MM:SS
	if len(t) == 7 {
		t = "0" + t
	}
	return t
}

// IsExcludedProduct returns true if product matches any configured excluded keyword (case-insensitive substring).
func IsExcludedProduct(product string, excluded []string) bool {
	p := strings.ToUpper(strings.TrimSpace(product))
	if p == "" {
		return false
	}
	for _, ex := range excluded {
		kw := strings.ToUpper(strings.TrimSpace(ex))
		if kw != "" && strings.Contains(p, kw) {
			return true
		}
	}
	return false
}

// FilterAndAggregate applies exclusion & exact end-time rules and aggregates counts per member.
// Per user rules: this month + last month are merged; multiple orders by the same member at the
// exact same end time each count separately (only identical non-empty OrderIDs are deduplicated).
func FilterAndAggregate(rows []RawOrderRow, cfg config.Config, thisPages, lastPages int) ScrapeDataset {
	cfg.Normalize()

	targetTimes := make(map[string]bool, len(cfg.TargetEndTimes))
	for _, t := range cfg.TargetEndTimes {
		norm := ExtractTimeOfDay(t)
		if norm == "" {
			norm = strings.TrimSpace(t)
		}
		if norm != "" {
			targetTimes[norm] = true
		}
	}

	ds := ScrapeDataset{
		ScrapedAt:      time.Now(),
		ThisMonthLabel: cfg.ThisMonthButtonText,
		LastMonthLabel: cfg.LastMonthButtonText,
		ThisMonthPages: thisPages,
		LastMonthPages: lastPages,
		TotalRawRows:   len(rows),
		Members:        make(map[string]MemberSummary),
	}

	seenOrderID := make(map[string]bool)
	excludedProductsSet := make(map[string]bool)
	validProductsSet := make(map[string]bool)

	for _, row := range rows {
		if row.MonthLabel == cfg.ThisMonthButtonText || row.MonthLabel == "本月" {
			ds.ThisMonthRawRows++
		} else if row.MonthLabel == cfg.LastMonthButtonText || row.MonthLabel == "上月" {
			ds.LastMonthRawRows++
		}

		oid := strings.TrimSpace(row.OrderID)
		if oid != "" {
			if seenOrderID[oid] {
				ds.DuplicateOrderIDs++
				continue
			}
			seenOrderID[oid] = true
		}

		prod := strings.TrimSpace(row.Product)
		if IsExcludedProduct(prod, cfg.ExcludedProducts) {
			ds.ExcludedProductRows++
			if prod != "" {
				excludedProductsSet[prod] = true
			}
			continue
		}

		tod := ExtractTimeOfDay(row.EndTime)
		if !targetTimes[tod] {
			ds.ExcludedTimeRows++
			continue
		}

		acc := CleanAccount(row.Account)
		if acc == "" {
			ds.EmptyAccountRows++
			continue
		}

		vo := ValidOrder{
			MonthLabel: row.MonthLabel,
			PageNum:    row.PageNum,
			OrderID:    oid,
			Account:    acc,
			Product:    prod,
			EndTime:    strings.TrimSpace(row.EndTime),
			TimeOfDay:  tod,
		}

		if prod != "" {
			validProductsSet[prod] = true
		}

		ms := ds.Members[acc]
		ms.Account = acc
		ms.TotalCount++
		if row.MonthLabel == cfg.ThisMonthButtonText || row.MonthLabel == "本月" {
			ms.ThisMonthCount++
			ds.ThisMonthValidRows++
		} else {
			ms.LastMonthCount++
			ds.LastMonthValidRows++
		}
		ms.Orders = append(ms.Orders, vo)
		ds.Members[acc] = ms
		ds.TotalValidRows++
	}

	ds.UniqueMembers = len(ds.Members)
	ds.ExcludedProductsFound = sortedKeys(excludedProductsSet)
	ds.ValidProductsFound = sortedKeys(validProductsSet)

	ranked := make([]MemberSummary, 0, len(ds.Members))
	for acc, ms := range ds.Members {
		sort.Slice(ms.Orders, func(i, j int) bool {
			return ms.Orders[i].EndTime > ms.Orders[j].EndTime
		})
		ds.Members[acc] = ms
		ranked = append(ranked, ms)
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].TotalCount != ranked[j].TotalCount {
			return ranked[i].TotalCount > ranked[j].TotalCount
		}
		return ranked[i].Account < ranked[j].Account
	})
	ds.RankedMembers = ranked
	return ds
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
