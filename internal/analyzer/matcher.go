package analyzer

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// PasteEntry represents one parsed account line from the operator's pasted input.
type PasteEntry struct {
	Account    string
	Note       string
	InputOrder int
}

// DuplicateInput reports an account pasted more than once in the input box.
type DuplicateInput struct {
	Account string `json:"account"`
	Times   int    `json:"times"`
}

// AccountAnalysisResult is the full overlap evaluation for one pasted member account.
type AccountAnalysisResult struct {
	Account        string       `json:"account"`
	Note           string       `json:"note,omitempty"`
	InputOrder     int          `json:"input_order"`
	MaxAllowed     int          `json:"max_allowed"`
	TotalCount     int          `json:"total_count"`
	ThisMonthCount int          `json:"this_month_count"`
	LastMonthCount int          `json:"last_month_count"`
	Group          string       `json:"group"` // "over" | "full" | "under" | "zero"
	StatusText     string       `json:"status_text"`
	Diff           int          `json:"diff"` // >0 over by Diff, <0 short by -Diff, 0 exact
	SimpleLine     string       `json:"simple_line"`
	DetailLine     string       `json:"detail_line"`
	Orders         []ValidOrder `json:"orders"`
}

// AnalysisReport holds grouped analysis output ready for UI display, clipboard copy, and CSV export.
type AnalysisReport struct {
	MaxAllowed       int                     `json:"max_allowed"`
	TotalInputUnique int                     `json:"total_input_unique"`
	TotalInputRaw    int                     `json:"total_input_raw"`
	Duplicates       []DuplicateInput        `json:"duplicates"`
	Over             []AccountAnalysisResult `json:"over"`
	Full             []AccountAnalysisResult `json:"full"`
	Under            []AccountAnalysisResult `json:"under"`
	Zero             []AccountAnalysisResult `json:"zero"`
	AllOrdered       []AccountAnalysisResult `json:"all_ordered"`
	CopyAllSimple    string                  `json:"copy_all_simple"`
	CopyAllDetail    string                  `json:"copy_all_detail"`
}

var (
	phoneTokenRe   = regexp.MustCompile(`1[3-9]\d{9}`)
	digitTokenRe   = regexp.MustCompile(`\d{6,20}`)
	splitMultiRe   = regexp.MustCompile(`[,，;；]+`)
)

// ParsePastedAccounts parses multi-line pasted text into unique account entries while tracking duplicates.
func ParsePastedAccounts(raw string, smartExtract bool) ([]PasteEntry, []DuplicateInput, int) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	entries := make([]PasteEntry, 0, len(lines))
	seenCount := make(map[string]int)
	dupOrder := make([]string, 0)
	totalRaw := 0

	push := func(acc, note string) {
		acc = CleanAccount(acc)
		if acc == "" {
			return
		}
		totalRaw++
		seenCount[acc]++
		if seenCount[acc] == 1 {
			entries = append(entries, PasteEntry{
				Account:    acc,
				Note:       strings.TrimSpace(note),
				InputOrder: len(entries) + 1,
			})
		} else if seenCount[acc] == 2 {
			dupOrder = append(dupOrder, acc)
		}
	}

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		// Support comma/semicolon-separated multiple accounts on a single line.
		segments := splitMultiRe.Split(line, -1)
		for _, seg := range segments {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			if !smartExtract {
				push(seg, "")
				continue
			}

			// If the segment contains only whitespace + one token, treat directly as account.
			fields := strings.Fields(seg)
			if len(fields) == 1 {
				// Still extract phone if user pasted e.g. "张三13800138001"
				if m := phoneTokenRe.FindString(seg); m != "" && m != seg {
					note := strings.TrimSpace(strings.Replace(seg, m, "", 1))
					push(m, note)
				} else {
					push(seg, "")
				}
				continue
			}

			// Multiple whitespace-separated tokens: prefer 11-digit mobile, then 6-20 digit ID.
			if m := phoneTokenRe.FindString(seg); m != "" {
				note := strings.TrimSpace(strings.Replace(seg, m, "", 1))
				push(m, note)
				continue
			}
			if m := digitTokenRe.FindString(seg); m != "" {
				note := strings.TrimSpace(strings.Replace(seg, m, "", 1))
				push(m, note)
				continue
			}
			// Fallback: each token might be a separate account if pasted space-separated
			for _, f := range fields {
				push(f, "")
			}
		}
	}

	dups := make([]DuplicateInput, 0, len(dupOrder))
	for _, acc := range dupOrder {
		dups = append(dups, DuplicateInput{
			Account: acc,
			Times:   seenCount[acc],
		})
	}
	return entries, dups, totalRaw
}

// AnalyzePastedAccounts evaluates pasted accounts against the scraped dataset.
// sortMode: "group_desc" (default: sort under/over by count desc) or "input_order".
func AnalyzePastedAccounts(rawInput string, ds ScrapeDataset, maxAllowed int, smartExtract bool, sortMode string) AnalysisReport {
	if maxAllowed <= 0 {
		maxAllowed = 10
	}
	entries, dups, totalRaw := ParsePastedAccounts(rawInput, smartExtract)

	rep := AnalysisReport{
		MaxAllowed:       maxAllowed,
		TotalInputUnique: len(entries),
		TotalInputRaw:    totalRaw,
		Duplicates:       dups,
		Over:             make([]AccountAnalysisResult, 0),
		Full:             make([]AccountAnalysisResult, 0),
		Under:            make([]AccountAnalysisResult, 0),
		Zero:             make([]AccountAnalysisResult, 0),
		AllOrdered:       make([]AccountAnalysisResult, 0, len(entries)),
	}

	for _, e := range entries {
		ms := ds.Members[e.Account]
		cnt := ms.TotalCount
		res := AccountAnalysisResult{
			Account:        e.Account,
			Note:           e.Note,
			InputOrder:     e.InputOrder,
			MaxAllowed:     maxAllowed,
			TotalCount:     cnt,
			ThisMonthCount: ms.ThisMonthCount,
			LastMonthCount: ms.LastMonthCount,
			Diff:           cnt - maxAllowed,
			Orders:         ms.Orders,
		}
		if res.Orders == nil {
			res.Orders = []ValidOrder{}
		}
		res.SimpleLine = fmt.Sprintf("%s，可跟%d，已跟%d", e.Account, maxAllowed, cnt)

		switch {
		case cnt > maxAllowed:
			res.Group = "over"
			res.StatusText = fmt.Sprintf("超出%d次", cnt-maxAllowed)
			res.DetailLine = fmt.Sprintf("%s，可跟%d，已跟%d（超出%d次｜本月%d+上月%d）",
				e.Account, maxAllowed, cnt, cnt-maxAllowed, ms.ThisMonthCount, ms.LastMonthCount)
			rep.Over = append(rep.Over, res)
		case cnt == maxAllowed:
			res.Group = "full"
			res.StatusText = "已跟满"
			res.DetailLine = fmt.Sprintf("%s，可跟%d，已跟%d（已跟满｜本月%d+上月%d）",
				e.Account, maxAllowed, cnt, ms.ThisMonthCount, ms.LastMonthCount)
			rep.Full = append(rep.Full, res)
		case cnt > 0:
			res.Group = "under"
			res.StatusText = fmt.Sprintf("少跟%d次", maxAllowed-cnt)
			res.DetailLine = fmt.Sprintf("%s，可跟%d，已跟%d（少跟%d次｜本月%d+上月%d）",
				e.Account, maxAllowed, cnt, maxAllowed-cnt, ms.ThisMonthCount, ms.LastMonthCount)
			rep.Under = append(rep.Under, res)
		default:
			res.Group = "zero"
			res.StatusText = fmt.Sprintf("少跟%d次（未跟过）", maxAllowed)
			res.DetailLine = fmt.Sprintf("%s，可跟%d，已跟0（少跟%d次）", e.Account, maxAllowed, maxAllowed)
			rep.Zero = append(rep.Zero, res)
		}
		rep.AllOrdered = append(rep.AllOrdered, res)
	}

	if sortMode != "input_order" {
		sort.Slice(rep.Over, func(i, j int) bool {
			if rep.Over[i].TotalCount != rep.Over[j].TotalCount {
				return rep.Over[i].TotalCount > rep.Over[j].TotalCount
			}
			return rep.Over[i].InputOrder < rep.Over[j].InputOrder
		})
		sort.Slice(rep.Under, func(i, j int) bool {
			if rep.Under[i].TotalCount != rep.Under[j].TotalCount {
				return rep.Under[i].TotalCount > rep.Under[j].TotalCount
			}
			return rep.Under[i].InputOrder < rep.Under[j].InputOrder
		})
	}

	rep.CopyAllSimple = buildGroupedCopyText(rep, false)
	rep.CopyAllDetail = buildGroupedCopyText(rep, true)
	return rep
}

func buildGroupedCopyText(rep AnalysisReport, detail bool) string {
	var sections []string
	addSection := func(title string, items []AccountAnalysisResult) {
		if len(items) == 0 {
			return
		}
		var b strings.Builder
		b.WriteString(fmt.Sprintf("【%s（%d人）】\n", title, len(items)))
		for _, it := range items {
			if detail {
				b.WriteString(it.DetailLine)
			} else {
				b.WriteString(it.SimpleLine)
			}
			b.WriteByte('\n')
		}
		sections = append(sections, strings.TrimRight(b.String(), "\n"))
	}

	addSection(fmt.Sprintf("超出%d次", rep.MaxAllowed), rep.Over)
	addSection(fmt.Sprintf("已跟满%d次", rep.MaxAllowed), rep.Full)
	addSection(fmt.Sprintf("未跟满%d次", rep.MaxAllowed), rep.Under)
	addSection("未查到跟单记录（0次）", rep.Zero)
	return strings.Join(sections, "\n\n")
}

// ExportCSV generates a UTF-8 BOM CSV file compatible with Windows Microsoft Excel.
func ExportCSV(rep AnalysisReport) ([]byte, error) {
	var buf bytes.Buffer
	// Write UTF-8 BOM for Excel Chinese display compatibility
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	w := csv.NewWriter(&buf)
	header := []string{
		"分组状态", "会员账号", "备注", "可跟次数", "已跟次数",
		"差额(正为超出/负为少跟)", "本月次数", "上月次数", "格式化文本", "命中的结束时间明细",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	writeGroup := func(label string, items []AccountAnalysisResult) error {
		for _, it := range items {
			times := make([]string, 0, len(it.Orders))
			for _, o := range it.Orders {
				times = append(times, fmt.Sprintf("[%s]%s(%s)", o.MonthLabel, o.EndTime, o.Product))
			}
			row := []string{
				label,
				it.Account,
				it.Note,
				strconv.Itoa(it.MaxAllowed),
				strconv.Itoa(it.TotalCount),
				strconv.Itoa(it.Diff),
				strconv.Itoa(it.ThisMonthCount),
				strconv.Itoa(it.LastMonthCount),
				it.SimpleLine,
				strings.Join(times, "; "),
			}
			if err := w.Write(row); err != nil {
				return err
			}
		}
		return nil
	}

	if err := writeGroup(fmt.Sprintf("超出%d次", rep.MaxAllowed), rep.Over); err != nil {
		return nil, err
	}
	if err := writeGroup(fmt.Sprintf("已跟满%d次", rep.MaxAllowed), rep.Full); err != nil {
		return nil, err
	}
	if err := writeGroup(fmt.Sprintf("未跟满%d次", rep.MaxAllowed), rep.Under); err != nil {
		return nil, err
	}
	if err := writeGroup("未跟过(0次)", rep.Zero); err != nil {
		return nil, err
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
