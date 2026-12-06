package parser

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"

	"contract-order-checker/internal/analyzer"
	"contract-order-checker/internal/config"
)

// BuildSampleXLSX creates a real OOXML .xlsx archive in memory exercising sharedStrings, rich text,
// inlineStr, sparse cell column jumps, numeric scientific-notation phone numbers, and Excel serial datetimes.
func BuildSampleXLSX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writePart := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		_, _ = w.Write([]byte(content))
	}

	writePart("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
</Types>`)

	writePart("xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="期货产品订单结算" sheetId="1" r:id="rId1"/></sheets>
</workbook>`)

	writePart("xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`)

	writePart("xl/styles.xml", `<?xml version="1.0" encoding="UTF-8"?>
<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <numFmts count="1">
    <numFmt numFmtId="164" formatCode="yyyy-mm-dd hh:mm:ss"/>
  </numFmts>
  <cellXfs count="2">
    <xf numFmtId="0"/>
    <xf numFmtId="164"/>
  </cellXfs>
</styleSheet>`)

	// Shared strings table (includes rich-text <r><t> entry!)
	writePart("xl/sharedStrings.xml", `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <si><t>期货产品订单结算导出报表</t></si>
  <si><t>代理线</t></si>
  <si><r><t>会员</t></r><r><t>账号</t></r></si>
  <si><t>产品名称</t></si>
  <si><t>实际买入时间</t></si>
  <si><t>买入时间</t></si>
  <si><t>结束时间</t></si>
  <si><t>XAU</t></si>
  <si><t>BTC</t></si>
  <si><t>2026-12-05 13:10:15</t></si>
</sst>`)

	// Excel serial for 2026-12-05 19:10:15:
	// Days from 1899-12-30 to 2026-12-05 = 46361
	// Fraction = (19*3600 + 10*60 + 15) / 86400 = 69015 / 86400 = 0.7987847222222222
	serial191015 := fmt.Sprintf("%.16f", 46361.0+69015.0/86400.0)

	// Row 1 is a banner row; Row 2 is the real header row; Rows 3..5 are data rows (with sparse skipped columns!)
	sheetXML := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1"><c r="A1" t="s"><v>0</v></c></row>
    <row r="2">
      <c r="A2" t="s"><v>1</v></c>
      <c r="B2" t="s"><v>2</v></c>
      <c r="C2" t="s"><v>3</v></c>
      <c r="G2" t="s"><v>4</v></c>
      <c r="H2" t="s"><v>5</v></c>
      <c r="I2" t="s"><v>6</v></c>
    </row>
    <row r="3">
      <c r="B3"><v>1.3800138001E10</v></c>
      <c r="C3" t="s"><v>7</v></c>
      <c r="I3" s="1"><v>%s</v></c>
    </row>
    <row r="4">
      <c r="B4" t="inlineStr"><is><t>13800138001</t></is></c>
      <c r="C4" t="inlineStr"><is><t>USOIL</t></is></c>
      <c r="I4" t="s"><v>9</v></c>
    </row>
    <row r="5">
      <c r="B5"><v>13800138002</v></c>
      <c r="C5" t="s"><v>8</v></c>
      <c r="I5" t="s"><v>9</v></c>
    </row>
  </sheetData>
</worksheet>`, serial191015)

	writePart("xl/worksheets/sheet1.xml", sheetXML)
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestParseXLSX_RealOOXMLAndEdgeCases(t *testing.T) {
	cfg := config.Default()
	data := BuildSampleXLSX(t)

	res, err := ParseSpreadsheetBytes(data, "orders.xlsx", "本月", cfg)
	if err != nil {
		t.Fatalf("ParseSpreadsheetBytes xlsx failed: %v", err)
	}
	if res.Format != "xlsx" {
		t.Fatalf("expected format xlsx, got %s", res.Format)
	}
	if len(res.Rows) != 3 {
		t.Fatalf("expected 3 rows, got %d: %+v", len(res.Rows), res.Rows)
	}

	// Row 1: scientific notation phone + Excel serial date 19:10:15
	if res.Rows[0].Account != "13800138001" {
		t.Fatalf("scientific notation phone not preserved: got %q", res.Rows[0].Account)
	}
	if res.Rows[0].Product != "XAU" {
		t.Fatalf("expected XAU, got %q", res.Rows[0].Product)
	}
	if res.Rows[0].EndTime != "2026-12-05 19:10:15" {
		t.Fatalf("Excel serial date mismatch: got %q", res.Rows[0].EndTime)
	}

	// Row 2: inlineStr + shared string 13:10:15
	if res.Rows[1].Account != "13800138001" || res.Rows[1].Product != "USOIL" || res.Rows[1].EndTime != "2026-12-05 13:10:15" {
		t.Fatalf("unexpected row 2: %+v", res.Rows[1])
	}

	// Feed into analyzer and verify BTC is excluded and 2 orders remain
	ds := analyzer.FilterAndAggregate(res.Rows, cfg, 1, 0)
	if ds.ExcludedProductRows != 1 || ds.TotalValidRows != 2 {
		t.Fatalf("unexpected filtered stats: excluded=%d valid=%d", ds.ExcludedProductRows, ds.TotalValidRows)
	}
	if ds.Members["13800138001"].TotalCount != 2 {
		t.Fatalf("expected 2 valid orders for 13800138001, got %d", ds.Members["13800138001"].TotalCount)
	}
}

func TestParseCSVAndHTMLAndLegacyXLS(t *testing.T) {
	cfg := config.Default()

	// UTF-8 BOM CSV
	csvBytes := append([]byte{0xEF, 0xBB, 0xBF}, []byte("代理线,会员账号,产品名称,买入时间,结束时间\n代理A线,13800138003,XAG,2026-12-05 19:10:00,2026-12-05 19:10:15\n")...)
	csvRes, err := ParseSpreadsheetBytes(csvBytes, "test.csv", "上月", cfg)
	if err != nil || len(csvRes.Rows) != 1 || csvRes.Rows[0].Account != "13800138003" || csvRes.Rows[0].EndTime != "2026-12-05 19:10:15" {
		t.Fatalf("CSV parse failed: err=%v res=%+v", err, csvRes)
	}

	// HTML-table .xls
	htmlBytes := []byte(`<html><body><table><tr><th>会员账号</th><th>产品名称</th><th>结束时间</th></tr><tr><td>13800138004</td><td>XAU</td><td>2026-12-05 13:10:15</td></tr></table></body></html>`)
	htmlRes, err := ParseSpreadsheetBytes(htmlBytes, "legacy.xls", "本月", cfg)
	if err != nil || htmlRes.Format != "html-xls" || len(htmlRes.Rows) != 1 || htmlRes.Rows[0].Account != "13800138004" {
		t.Fatalf("HTML-XLS parse failed: err=%v res=%+v", err, htmlRes)
	}

	// Binary OLE2 .xls should return ErrLegacyBinaryXLS
	ole2 := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	_, err = ParseSpreadsheetBytes(ole2, "old.xls", "本月", cfg)
	if err == nil || !strings.Contains(err.Error(), ".xls") {
		t.Fatalf("expected ErrLegacyBinaryXLS, got %v", err)
	}
}
