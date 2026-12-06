package parser

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"contract-order-checker/internal/analyzer"
	"contract-order-checker/internal/config"
)

// ErrLegacyBinaryXLS indicates an old BIFF8/OLE2 binary .xls file that requires pagination fallback.
var ErrLegacyBinaryXLS = errors.New("检测到旧版二进制 .xls (Excel 97-2003) 格式，暂不支持直接解析")

// ParseResult returns parsed order rows alongside detected column metadata.
type ParseResult struct {
	Format     string
	Headers    []string
	ColMap     map[string]int
	Rows       []analyzer.RawOrderRow
	TotalLines int
}

// ParseSpreadsheetFile reads a .xlsx, .csv, or HTML-table .xls file from disk and extracts order rows.
func ParseSpreadsheetFile(filePath, monthLabel string, cfg config.Config) (ParseResult, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return ParseResult{}, fmt.Errorf("读取导出文件失败: %w", err)
	}
	return ParseSpreadsheetBytes(data, filePath, monthLabel, cfg)
}

// ParseSpreadsheetBytes parses spreadsheet bytes in .xlsx, .csv, or HTML-table .xls format.
func ParseSpreadsheetBytes(data []byte, filename, monthLabel string, cfg config.Config) (ParseResult, error) {
	cfg.Normalize()
	if len(data) == 0 {
		return ParseResult{}, errors.New("导出文件为空")
	}

	// Detect format by magic bytes first (more reliable than file extension)
	if len(data) >= 4 && data[0] == 0x50 && data[1] == 0x4B && data[2] == 0x03 && data[3] == 0x04 {
		grid, err := readXLSXGrid(data)
		if err != nil {
			return ParseResult{}, err
		}
		return gridToOrders(grid, "xlsx", monthLabel, cfg)
	}
	if len(data) >= 4 && data[0] == 0xD0 && data[1] == 0xCF && data[2] == 0x11 && data[3] == 0xE0 {
		return ParseResult{}, ErrLegacyBinaryXLS
	}

	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	lowerHead := strings.ToLower(string(trimmed[:min(len(trimmed), 256)]))
	if strings.Contains(lowerHead, "<html") || strings.Contains(lowerHead, "<table") || strings.Contains(lowerHead, "<!doctype html") {
		grid := readHTMLTableGrid(string(trimmed))
		if len(grid) > 0 {
			return gridToOrders(grid, "html-xls", monthLabel, cfg)
		}
	}

	// Default to CSV (UTF-8 / UTF-8 BOM)
	grid, err := readCSVGrid(trimmed)
	if err != nil {
		return ParseResult{}, fmt.Errorf("解析表格文件 %s 失败: %w", filename, err)
	}
	return gridToOrders(grid, "csv", monthLabel, cfg)
}

// ----- Pure-Go OOXML (.xlsx) Reader -----

type xlsxCell struct {
	Raw      string
	Type     string // "s", "inlineStr", "str", "b", "n", ""
	StyleIdx int
}

type xlsxSharedStrings struct {
	SI []xlsxSI `xml:"si"`
}

type xlsxSI struct {
	T string    `xml:"t"`
	R []xlsxRun `xml:"r"`
}

type xlsxRun struct {
	T string `xml:"t"`
}

type xlsxStyles struct {
	NumFmts struct {
		Items []struct {
			ID   int    `xml:"numFmtId,attr"`
			Code string `xml:"formatCode,attr"`
		} `xml:"numFmt"`
	} `xml:"numFmts"`
	CellXfs struct {
		Items []struct {
			NumFmtID int `xml:"numFmtId,attr"`
		} `xml:"xf"`
	} `xml:"cellXfs"`
}

type xlsxWorkbook struct {
	Sheets struct {
		Items []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
			ID2  string `xml:"id,attr"`
		} `xml:"sheet"`
	} `xml:"sheets"`
}

type xlsxRels struct {
	Items []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
	} `xml:"Relationship"`
}

func readXLSXGrid(data []byte) ([][]xlsxCell, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("打开 xlsx 压缩包失败: %w", err)
	}

	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		norm := strings.ToLower(strings.TrimPrefix(path.Clean(strings.ReplaceAll(f.Name, "\\", "/")), "/"))
		files[norm] = f
	}

	// 1. Load sharedStrings.xml if present
	var sharedStrings []string
	if sf, ok := files["xl/sharedstrings.xml"]; ok {
		sharedStrings, err = parseSharedStrings(sf)
		if err != nil {
			return nil, fmt.Errorf("解析 sharedStrings.xml 失败: %w", err)
		}
	}

	// 2. Load styles.xml to detect date-formatted style indices
	dateStyleSet := make(map[int]bool)
	if stf, ok := files["xl/styles.xml"]; ok {
		dateStyleSet = parseDateStyleIndices(stf)
	}

	// 3. Locate first worksheet XML
	sheetPath := resolveFirstSheetPath(files)
	sheetFile, ok := files[sheetPath]
	if !ok {
		return nil, fmt.Errorf("xlsx 中未找到工作表 (%s)", sheetPath)
	}

	return parseWorksheet(sheetFile, sharedStrings, dateStyleSet)
}

func parseSharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var out []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "si" {
			continue
		}
		var si xlsxSI
		if err := dec.DecodeElement(&si, &se); err != nil {
			return out, err
		}
		if len(si.R) > 0 {
			var b strings.Builder
			for _, run := range si.R {
				b.WriteString(run.T)
			}
			out = append(out, b.String())
		} else {
			out = append(out, si.T)
		}
	}
	return out, nil
}

func parseDateStyleIndices(f *zip.File) map[int]bool {
	res := make(map[int]bool)
	rc, err := f.Open()
	if err != nil {
		return res
	}
	defer rc.Close()

	var st xlsxStyles
	if err := xml.NewDecoder(rc).Decode(&st); err != nil {
		return res
	}
	customDateFmt := make(map[int]bool)
	for _, nf := range st.NumFmts.Items {
		if looksLikeDateFormatCode(nf.Code) {
			customDateFmt[nf.ID] = true
		}
	}
	for idx, xf := range st.CellXfs.Items {
		id := xf.NumFmtID
		if isBuiltinDateNumFmt(id) || customDateFmt[id] {
			res[idx] = true
		}
	}
	return res
}

func isBuiltinDateNumFmt(id int) bool {
	return (id >= 14 && id <= 22) || (id >= 27 && id <= 36) || (id >= 45 && id <= 47) || (id >= 50 && id <= 58)
}

func looksLikeDateFormatCode(code string) bool {
	c := strings.ToLower(code)
	// Strip quoted literals and color brackets
	c = regexp.MustCompile(`"[^"]*"|\[[^\]]*\]`).ReplaceAllString(c, "")
	return strings.ContainsAny(c, "ymdhs") && (strings.Contains(c, ":") || strings.Contains(c, "-") || strings.Contains(c, "/"))
}

func resolveFirstSheetPath(files map[string]*zip.File) string {
	if wbFile, ok := files["xl/workbook.xml"]; ok {
		if rc, err := wbFile.Open(); err == nil {
			var wb xlsxWorkbook
			decErr := xml.NewDecoder(rc).Decode(&wb)
			rc.Close()
			if decErr == nil && len(wb.Sheets.Items) > 0 {
				rid := wb.Sheets.Items[0].RID
				if rid == "" {
					rid = wb.Sheets.Items[0].ID2
				}
				if rid != "" {
					if relFile, ok := files["xl/_rels/workbook.xml.rels"]; ok {
						if rrc, err := relFile.Open(); err == nil {
							var rels xlsxRels
							rErr := xml.NewDecoder(rrc).Decode(&rels)
							rrc.Close()
							if rErr == nil {
								for _, rel := range rels.Items {
									if rel.ID == rid {
										target := strings.TrimPrefix(strings.ReplaceAll(rel.Target, "\\", "/"), "/")
										if !strings.HasPrefix(strings.ToLower(target), "xl/") {
											target = path.Join("xl", target)
										}
										norm := strings.ToLower(path.Clean(target))
										if _, exists := files[norm]; exists {
											return norm
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if _, ok := files["xl/worksheets/sheet1.xml"]; ok {
		return "xl/worksheets/sheet1.xml"
	}
	for k := range files {
		if strings.HasPrefix(k, "xl/worksheets/sheet") && strings.HasSuffix(k, ".xml") {
			return k
		}
	}
	return "xl/worksheets/sheet1.xml"
}

func parseWorksheet(f *zip.File, sharedStrings []string, dateStyleSet map[int]bool) ([][]xlsxCell, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	var rows [][]xlsxCell

	type xmlCell struct {
		Ref   string `xml:"r,attr"`
		Type  string `xml:"t,attr"`
		Style int    `xml:"s,attr"`
		V     string `xml:"v"`
		IS    struct {
			T string    `xml:"t"`
			R []xlsxRun `xml:"r"`
		} `xml:"is"`
	}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return rows, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "row" {
			continue
		}

		var rowCells []xlsxCell
		colCursor := 0
		for {
			inner, err := dec.Token()
			if err != nil {
				return rows, err
			}
			if ee, ok := inner.(xml.EndElement); ok && ee.Name.Local == "row" {
				break
			}
			cse, ok := inner.(xml.StartElement)
			if !ok || cse.Name.Local != "c" {
				continue
			}
			var xc xmlCell
			if err := dec.DecodeElement(&xc, &cse); err != nil {
				return rows, err
			}

			colIdx := colCursor
			if parsedIdx, ok := parseExcelColIndex(xc.Ref); ok {
				colIdx = parsedIdx
			}
			colCursor = colIdx + 1

			if colIdx >= len(rowCells) {
				grown := make([]xlsxCell, colIdx+1)
				copy(grown, rowCells)
				rowCells = grown
			}

			val := ""
			switch xc.Type {
			case "s":
				if idx, err := strconv.Atoi(strings.TrimSpace(xc.V)); err == nil && idx >= 0 && idx < len(sharedStrings) {
					val = sharedStrings[idx]
				}
			case "inlineStr":
				if len(xc.IS.R) > 0 {
					var b strings.Builder
					for _, run := range xc.IS.R {
						b.WriteString(run.T)
					}
					val = b.String()
				} else {
					val = xc.IS.T
				}
			case "str", "e":
				val = xc.V
			case "b":
				if xc.V == "1" {
					val = "TRUE"
				} else {
					val = "FALSE"
				}
			default:
				// Numeric or untyped value: check date style first
				val = strings.TrimSpace(xc.V)
				if val != "" && dateStyleSet[xc.Style] {
					if formatted, ok := formatExcelSerialDate(val); ok {
						val = formatted
					}
				}
			}

			rowCells[colIdx] = xlsxCell{
				Raw:      val,
				Type:     xc.Type,
				StyleIdx: xc.Style,
			}
		}

		if len(rowCells) > 0 {
			rows = append(rows, rowCells)
		}
	}

	return rows, nil
}

// parseExcelColIndex converts "A1" -> 0, "J12" -> 9, "AA5" -> 26.
func parseExcelColIndex(cellRef string) (int, bool) {
	if cellRef == "" {
		return 0, false
	}
	col := 0
	found := false
	for i := 0; i < len(cellRef); i++ {
		ch := cellRef[i]
		if ch >= 'A' && ch <= 'Z' {
			col = col*26 + int(ch-'A'+1)
			found = true
		} else if ch >= 'a' && ch <= 'z' {
			col = col*26 + int(ch-'a'+1)
			found = true
		} else {
			break
		}
	}
	if !found {
		return 0, false
	}
	return col - 1, true
}

// formatExcelSerialDate converts an Excel serial number (e.g. 46361.79878472222) into "2026-12-05 19:10:15".
func formatExcelSerialDate(raw string) (string, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 1 || f > 2958465 {
		return "", false
	}
	days := int(math.Floor(f))
	frac := f - float64(days)
	secs := int64(math.Round(frac * 86400.0))
	if secs >= 86400 {
		days++
		secs -= 86400
	}
	// Excel 1900 date system epoch is 1899-12-30 (accounting for Excel's 1900 leap-year bug)
	base := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
	ts := base.AddDate(0, 0, days).Add(time.Duration(secs) * time.Second)
	return ts.Format("2006-01-02 15:04:05"), true
}

// formatAccountFromSpreadsheet preserves 11-digit phone numbers even if Excel stored them as 1.3800138001E10.
func formatAccountFromSpreadsheet(c xlsxCell) string {
	s := strings.TrimSpace(c.Raw)
	if s == "" {
		return ""
	}
	if c.Type == "" || c.Type == "n" {
		if strings.ContainsAny(s, "eE.") {
			if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				if math.Abs(f-math.Round(f)) < 1e-6 && math.Abs(f) < 1e15 {
					return strconv.FormatInt(int64(math.Round(f)), 10)
				}
			}
		}
	}
	return analyzer.CleanAccount(s)
}

// formatEndTimeFromSpreadsheet handles both standard datetime strings and unstyled Excel serial dates.
func formatEndTimeFromSpreadsheet(c xlsxCell) string {
	s := strings.TrimSpace(c.Raw)
	if s == "" {
		return ""
	}
	if analyzer.ExtractTimeOfDay(s) != "" {
		return s
	}
	// If the cell is a numeric serial date without an explicit date style ID (years 1995..2105)
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 35000 && f <= 75000 {
		if formatted, ok := formatExcelSerialDate(s); ok {
			return formatted
		}
	}
	return s
}

// ----- CSV & HTML-Table Readers -----

func readCSVGrid(data []byte) ([][]xlsxCell, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	grid := make([][]xlsxCell, 0, len(records))
	for _, rec := range records {
		row := make([]xlsxCell, len(rec))
		for i, v := range rec {
			row[i] = xlsxCell{Raw: v, Type: "str"}
		}
		grid = append(grid, row)
	}
	return grid, nil
}

var (
	htmlRowRe  = regexp.MustCompile(`(?is)<tr\b[^>]*>(.*?)</tr>`)
	htmlCellRe = regexp.MustCompile(`(?is)<t[dh]\b[^>]*>(.*?)</t[dh]>`)
	htmlTagRe  = regexp.MustCompile(`(?s)<[^>]+>`)
)

func readHTMLTableGrid(htmlStr string) [][]xlsxCell {
	rowMatches := htmlRowRe.FindAllStringSubmatch(htmlStr, -1)
	grid := make([][]xlsxCell, 0, len(rowMatches))
	for _, rm := range rowMatches {
		cellMatches := htmlCellRe.FindAllStringSubmatch(rm[1], -1)
		if len(cellMatches) == 0 {
			continue
		}
		row := make([]xlsxCell, len(cellMatches))
		for i, cm := range cellMatches {
			txt := htmlTagRe.ReplaceAllString(cm[1], "")
			txt = strings.ReplaceAll(txt, "&nbsp;", " ")
			txt = strings.TrimSpace(txt)
			row[i] = xlsxCell{Raw: txt, Type: "str"}
		}
		grid = append(grid, row)
	}
	return grid
}

// ----- Unified Header Detection & Row Mapping -----

func normHeader(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) || r == '\ufeff' || r == '\u200b' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func findColumnIdx(headers, keywords, forbidden []string) int {
	// Pass 1: exact match in keyword priority order
	for _, kw := range keywords {
		k := normHeader(kw)
		for i, h := range headers {
			if h == k {
				return i
			}
		}
	}
	// Pass 2: substring match excluding forbidden headers
	for _, kw := range keywords {
		k := normHeader(kw)
		for i, h := range headers {
			if h == "" || !strings.Contains(h, k) {
				continue
			}
			skip := false
			for _, f := range forbidden {
				if strings.Contains(h, f) {
					skip = true
					break
				}
			}
			if !skip {
				return i
			}
		}
	}
	return -1
}

func mapHeaderRow(row []xlsxCell, cfg config.Config) ([]string, map[string]int, int) {
	headers := make([]string, len(row))
	for i, c := range row {
		headers[i] = normHeader(c.Raw)
	}
	colMap := map[string]int{
		"account": findColumnIdx(headers, cfg.AccountColumns, []string{"代理", "团队长", "推荐"}),
		"product": findColumnIdx(headers, cfg.ProductColumns, []string{"ID", "id", "编号"}),
		"endTime": findColumnIdx(headers, cfg.EndTimeColumns, []string{"买入", "创建", "下单"}),
		"amount":  findColumnIdx(headers, cfg.AmountColumns, []string{"开仓", "平仓", "盈亏", "保证金", "手续费", "总计"}),
		"orderId": findColumnIdx(headers, cfg.OrderIDColumns, []string{"产品", "会员", "用户"}),
	}
	score := 0
	if colMap["account"] >= 0 {
		score += 3
	}
	if colMap["product"] >= 0 {
		score += 3
	}
	if colMap["endTime"] >= 0 {
		score += 3
	}
	if colMap["amount"] >= 0 {
		score += 1
	}
	if colMap["orderId"] >= 0 {
		score += 1
	}
	return headers, colMap, score
}

func gridToOrders(grid [][]xlsxCell, format, monthLabel string, cfg config.Config) (ParseResult, error) {
	if len(grid) == 0 {
		return ParseResult{Format: format}, errors.New("导出表格没有任何数据行")
	}

	// Scan up to the first 10 rows to locate the true header row (handles optional RuoYi title banner rows)
	bestRowIdx := 0
	bestScore := -1
	var bestHeaders []string
	var bestColMap map[string]int

	limit := min(len(grid), 10)
	for i := 0; i < limit; i++ {
		hdrs, cm, sc := mapHeaderRow(grid[i], cfg)
		if sc > bestScore {
			bestScore = sc
			bestRowIdx = i
			bestHeaders = hdrs
			bestColMap = cm
		}
	}

	if bestColMap["account"] < 0 || bestColMap["endTime"] < 0 {
		return ParseResult{
			Format:  format,
			Headers: bestHeaders,
			ColMap:  bestColMap,
		}, fmt.Errorf("导出文件中未识别到必要列（会员账号=%d, 产品名称=%d, 结束时间=%d），表头=%v",
			bestColMap["account"], bestColMap["product"], bestColMap["endTime"], bestHeaders)
	}

	dataRows := grid[bestRowIdx+1:]
	out := make([]analyzer.RawOrderRow, 0, len(dataRows))

	for idx, r := range dataRows {
		getCell := func(ci int) xlsxCell {
			if ci < 0 || ci >= len(r) {
				return xlsxCell{}
			}
			return r[ci]
		}
		acc := formatAccountFromSpreadsheet(getCell(bestColMap["account"]))
		prod := strings.TrimSpace(getCell(bestColMap["product"]).Raw)
		endT := formatEndTimeFromSpreadsheet(getCell(bestColMap["endTime"]))
		amt := strings.TrimSpace(getCell(bestColMap["amount"]).Raw)
		oid := strings.TrimSpace(getCell(bestColMap["orderId"]).Raw)

		// Skip blank or summary footer rows (e.g. "合计")
		if acc == "" && prod == "" && endT == "" {
			continue
		}
		if acc == "合计" || acc == "总计" || prod == "合计" {
			continue
		}

		out = append(out, analyzer.RawOrderRow{
			MonthLabel: monthLabel,
			PageNum:    idx + 1, // 1-based data row number inside exported file
			OrderID:    oid,
			Account:    acc,
			Product:    prod,
			EndTime:    endT,
			Amount:     amt,
		})
	}

	return ParseResult{
		Format:     format,
		Headers:    bestHeaders,
		ColMap:     bestColMap,
		Rows:       out,
		TotalLines: len(dataRows),
	}, nil
}
