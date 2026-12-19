package exporter

import (
	"bytes"
	"fmt"

	"github.com/go-pdf/fpdf"
	"github.com/xuri/excelize/v2"

	"github.com/masjidfin/backend/services/reporting-service/internal/domain/entity"
)

// DefaultReportHeader is the standard TakmirAmanah header/footer title for exported financial documents.
const DefaultReportHeader = "TakmirAmanah — Laporan Keuangan Masjid & Musholla (Standar ISAK 35)"

// ExportWeeklyExcel generates a multi-sheet .xlsx workbook (Ringkasan Dana + Transaksi).
func ExportWeeklyExcel(mosqueTitle string, rep *entity.WeeklyFridayReport) ([]byte, error) {
	if mosqueTitle == "" {
		mosqueTitle = DefaultReportHeader
	}
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()

	sheet1 := "Ringkasan Dana"
	_ = f.SetSheetName("Sheet1", sheet1)
	_ = f.SetCellValue(sheet1, "A1", mosqueTitle)
	_ = f.SetCellValue(sheet1, "A2", fmt.Sprintf("Laporan Kas Jumat (%s s/d %s)", rep.StartDate, rep.EndDate))

	headers := []string{"Kode", "Nama Dana", "Kategori ISAK 35", "Total Masuk (Rp)", "Total Keluar (Rp)", "Saldo (Rp)"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = f.SetCellValue(sheet1, cell, h)
	}
	for idx, fb := range rep.FundBalances {
		row := idx + 5
		_ = f.SetCellValue(sheet1, fmt.Sprintf("A%d", row), fb.FundCode)
		_ = f.SetCellValue(sheet1, fmt.Sprintf("B%d", row), fb.FundName)
		_ = f.SetCellValue(sheet1, fmt.Sprintf("C%d", row), fb.RestrictionType)
		_ = f.SetCellValue(sheet1, fmt.Sprintf("D%d", row), fb.TotalInflow)
		_ = f.SetCellValue(sheet1, fmt.Sprintf("E%d", row), fb.TotalOutflow)
		_ = f.SetCellValue(sheet1, fmt.Sprintf("F%d", row), fb.Balance)
	}
	footerRow := len(rep.FundBalances) + 6
	_ = f.SetCellValue(sheet1, fmt.Sprintf("A%d", footerRow), DefaultReportHeader)

	sheet2 := "Rincian Transaksi"
	_, _ = f.NewSheet(sheet2)
	txHeaders := []string{"Tanggal", "No Jurnal", "Dana", "Uraian", "Pemasukan (Rp)", "Pengeluaran (Rp)"}
	for i, h := range txHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		_ = f.SetCellValue(sheet2, cell, h)
	}
	for idx, tx := range rep.Transactions {
		row := idx + 2
		_ = f.SetCellValue(sheet2, fmt.Sprintf("A%d", row), tx.TransactionDate)
		_ = f.SetCellValue(sheet2, fmt.Sprintf("B%d", row), tx.EntryNumber)
		_ = f.SetCellValue(sheet2, fmt.Sprintf("C%d", row), tx.FundCode)
		_ = f.SetCellValue(sheet2, fmt.Sprintf("D%d", row), tx.Description)
		_ = f.SetCellValue(sheet2, fmt.Sprintf("E%d", row), tx.Inflow)
		_ = f.SetCellValue(sheet2, fmt.Sprintf("F%d", row), tx.Outflow)
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, fmt.Errorf("write xlsx: %w", err)
	}
	return buf.Bytes(), nil
}

// ExportWeeklyPDF generates a printable A4 PDF report for Mosque Friday announcements.
func ExportWeeklyPDF(mosqueTitle string, rep *entity.WeeklyFridayReport) ([]byte, error) {
	if mosqueTitle == "" {
		mosqueTitle = DefaultReportHeader
	}
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-15)
		pdf.SetFont("Arial", "I", 8)
		pdf.CellFormat(190, 10, "TakmirAmanah - Laporan Keuangan Masjid & Musholla (Standar ISAK 35)", "", 0, "C", false, 0, "")
	})
	pdf.AddPage()

	pdf.SetFont("Arial", "B", 13)
	pdf.CellFormat(190, 8, mosqueTitle, "", 1, "C", false, 0, "")
	pdf.SetFont("Arial", "", 10)
	pdf.CellFormat(190, 6, fmt.Sprintf("TakmirAmanah - Laporan Keuangan Masjid & Musholla (Standar ISAK 35) | Periode %s s/d %s", rep.StartDate, rep.EndDate), "", 1, "C", false, 0, "")
	pdf.Ln(4)

	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(190, 7, fmt.Sprintf("Total Masuk: %s   |   Total Keluar: %s   |   Saldo Akhir: %s",
		entity.FormatRupiah(rep.TotalInflow),
		entity.FormatRupiah(rep.TotalOutflow),
		entity.FormatRupiah(rep.ClosingBalance),
	), "TB", 1, "L", false, 0, "")
	pdf.Ln(4)

	pdf.SetFont("Arial", "B", 9)
	pdf.CellFormat(20, 7, "Kode", "1", 0, "C", false, 0, "")
	pdf.CellFormat(75, 7, "Nama Dana", "1", 0, "L", false, 0, "")
	pdf.CellFormat(35, 7, "Kategori", "1", 0, "C", false, 0, "")
	pdf.CellFormat(60, 7, "Saldo Akhir", "1", 1, "R", false, 0, "")

	pdf.SetFont("Arial", "", 9)
	for _, fb := range rep.FundBalances {
		pdf.CellFormat(20, 6, fb.FundCode, "1", 0, "C", false, 0, "")
		pdf.CellFormat(75, 6, fb.FundName, "1", 0, "L", false, 0, "")
		pdf.CellFormat(35, 6, fb.RestrictionType, "1", 0, "C", false, 0, "")
		pdf.CellFormat(60, 6, entity.FormatRupiah(fb.Balance), "1", 1, "R", false, 0, "")
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("render pdf: %w", err)
	}
	return buf.Bytes(), nil
}
