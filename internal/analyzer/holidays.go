package analyzer

import (
	"fmt"
	"strings"
	"time"
)

// DateHolidayInfo describes whether a given YYYY-MM-DD date qualifies as a weekend or statutory holiday.
type DateHolidayInfo struct {
	Date        string `json:"date"`
	WeekdayName string `json:"weekday_name"`
	IsWeekend   bool   `json:"is_weekend"`
	IsHoliday   bool   `json:"is_holiday"`
	HolidayName string `json:"holiday_name,omitempty"`
	Eligible    bool   `json:"eligible"`
	SummaryText string `json:"summary_text"`
}

// Official China statutory holiday dates published by the General Office of the State Council:
// - 2025: 国办发明电〔2024〕12号
// - 2026: 国办发明电〔2025〕7号
// - 2027: 国办发明电〔2026〕10号
var builtinCNHolidays = map[string]string{
	// 2025
	"2025-01-01": "元旦",
	"2025-01-28": "春节", "2025-01-29": "春节", "2025-01-30": "春节", "2025-01-31": "春节",
	"2025-02-01": "春节", "2025-02-02": "春节", "2025-02-03": "春节", "2025-02-04": "春节",
	"2025-04-04": "清明节", "2025-04-05": "清明节", "2025-04-06": "清明节",
	"2025-05-01": "劳动节", "2025-05-02": "劳动节", "2025-05-03": "劳动节", "2025-05-04": "劳动节", "2025-05-05": "劳动节",
	"2025-05-31": "端午节", "2025-06-01": "端午节", "2025-06-02": "端午节",
	"2025-10-01": "国庆节/中秋节", "2025-10-02": "国庆节/中秋节", "2025-10-03": "国庆节/中秋节", "2025-10-04": "国庆节/中秋节",
	"2025-10-05": "国庆节/中秋节", "2025-10-06": "国庆节/中秋节", "2025-10-07": "国庆节/中秋节", "2025-10-08": "国庆节/中秋节",

	// 2026 (国办发明电〔2025〕7号)
	"2026-01-01": "元旦", "2026-01-02": "元旦", "2026-01-03": "元旦",
	"2026-02-15": "春节", "2026-02-16": "春节", "2026-02-17": "春节", "2026-02-18": "春节", "2026-02-19": "春节",
	"2026-02-20": "春节", "2026-02-21": "春节", "2026-02-22": "春节", "2026-02-23": "春节",
	"2026-04-04": "清明节", "2026-04-05": "清明节", "2026-04-06": "清明节",
	"2026-05-01": "劳动节", "2026-05-02": "劳动节", "2026-05-03": "劳动节", "2026-05-04": "劳动节", "2026-05-05": "劳动节",
	"2026-06-19": "端午节", "2026-06-20": "端午节", "2026-06-21": "端午节",
	"2026-09-25": "中秋节", "2026-09-26": "中秋节", "2026-09-27": "中秋节",
	"2026-10-01": "国庆节", "2026-10-02": "国庆节", "2026-10-03": "国庆节", "2026-10-04": "国庆节",
	"2026-10-05": "国庆节", "2026-10-06": "国庆节", "2026-10-07": "国庆节",

	// 2027 (国办发明电〔2026〕10号)
	"2027-01-01": "元旦", "2027-01-02": "元旦", "2027-01-03": "元旦",
	"2027-02-05": "春节", "2027-02-06": "春节", "2027-02-07": "春节", "2027-02-08": "春节", "2027-02-09": "春节",
	"2027-02-10": "春节", "2027-02-11": "春节", "2027-02-12": "春节", "2027-02-13": "春节",
	"2027-04-03": "清明节", "2027-04-04": "清明节", "2027-04-05": "清明节",
	"2027-05-01": "劳动节", "2027-05-02": "劳动节", "2027-05-03": "劳动节", "2027-05-04": "劳动节", "2027-05-05": "劳动节",
	"2027-06-09": "端午节",
	"2027-09-15": "中秋节",
	"2027-10-01": "国庆节", "2027-10-02": "国庆节", "2027-10-03": "国庆节", "2027-10-04": "国庆节",
	"2027-10-05": "国庆节", "2027-10-06": "国庆节", "2027-10-07": "国庆节",
}

var cnWeekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// CheckValueAddedDate evaluates whether dateStr (YYYY-MM-DD) is Saturday, Sunday, or a Chinese statutory/custom holiday.
func CheckValueAddedDate(dateStr string, customHolidays []string) DateHolidayInfo {
	norm := strings.ReplaceAll(strings.TrimSpace(dateStr), "/", "-")
	if len(norm) > 10 {
		norm = norm[:10]
	}
	t, err := time.Parse("2006-01-02", norm)
	if err != nil {
		return DateHolidayInfo{
			Date:        norm,
			Eligible:    false,
			SummaryText: fmt.Sprintf("无效日期（%s）", norm),
		}
	}

	wd := t.Weekday()
	wdName := cnWeekdays[wd]
	isWeekend := wd == time.Saturday || wd == time.Sunday

	holidayName := builtinCNHolidays[norm]
	isHoliday := holidayName != ""
	if !isHoliday {
		for _, ch := range customHolidays {
			if strings.ReplaceAll(strings.TrimSpace(ch), "/", "-") == norm {
				isHoliday = true
				holidayName = "自定义节假日"
				break
			}
		}
	}

	eligible := isWeekend || isHoliday
	var reason string
	switch {
	case isHoliday && isWeekend:
		reason = fmt.Sprintf("%s（法定节假日·%s）", wdName, holidayName)
	case isHoliday:
		reason = fmt.Sprintf("%s（法定节假日·%s）", wdName, holidayName)
	case isWeekend:
		reason = fmt.Sprintf("%s（周末）", wdName)
	default:
		reason = fmt.Sprintf("%s（非周末/非节假日）", wdName)
	}

	return DateHolidayInfo{
		Date:        norm,
		WeekdayName: wdName,
		IsWeekend:   isWeekend,
		IsHoliday:   isHoliday,
		HolidayName: holidayName,
		Eligible:    eligible,
		SummaryText: fmt.Sprintf("%s %s", norm, reason),
	}
}
