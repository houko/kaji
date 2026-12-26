package office

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

// rawValues reads numbers as they are saved, without their format.
var rawValues = excelize.Options{RawCellValue: true}

// Reading returns the document in data with edits as a file for a viewer that draws what files hold and calculates nothing. The formulas of a workbook whose results the file lacks, as after an edit or in files written by programs other than Excel, are replaced by their results, so the file is for viewing only and never for saving.
//
// Without edits, data that needs no change or that cannot be read comes back as it is: the viewer says what is wrong with it.
func Reading(ctx context.Context, name string, data []byte, edits Edits) (out []byte, err error) {
	workbook := KindOf(name) == KindWorkbook
	if !workbook && len(edits) == 0 {
		return data, nil
	}
	// As in Load, a damaged file must not take the app with it.
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("damaged document: %v", r)
		}
		if err != nil && len(edits) == 0 {
			out, err = data, nil
		}
	}()
	doc, err := Load(name, data, edits)
	if err != nil {
		return nil, err
	}
	if workbook {
		if _, err := doc.book.ensureExcelize(); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, calculationTime)
		defer cancel()
		filled, err := doc.book.fillResults(ctx)
		if err != nil {
			return nil, err
		}
		if !filled && len(edits) == 0 {
			return data, nil
		}
	}
	return doc.Bytes()
}

// fillResults puts the result of every formula that has none saved in the formula's place and reports whether there were any. One that cannot be calculated shows as its text, as in the editor's grid.
func (b *workbook) fillResults(ctx context.Context) (bool, error) {
	type result struct{ sheet, cell, text string }
	var results []result
	// All are calculated before the first is written, as one needs the formulas of others.
	for _, sheet := range b.file.GetSheetList() {
		for cell, formula := range b.formulas(sheet) {
			if saved, err := b.file.GetCellValue(sheet, cell, rawValues); err != nil || saved != "" {
				continue
			}
			text := "=" + formula
			if ctx.Err() == nil {
				if value, err := b.file.CalcCellValue(sheet, cell, rawValues); err == nil || strings.HasPrefix(value, "#") {
					text = value
				}
			}
			results = append(results, result{sheet, cell, text})
		}
	}
	for _, r := range results {
		var err error
		if n, parseErr := strconv.ParseFloat(r.text, 64); parseErr == nil && plainNumber(r.text, n) {
			err = b.file.SetCellFloat(r.sheet, r.cell, n, -1, 64)
		} else if r.text == "TRUE" || r.text == "FALSE" {
			err = b.file.SetCellBool(r.sheet, r.cell, r.text == "TRUE")
		} else {
			err = b.file.SetCellStr(r.sheet, r.cell, r.text)
		}
		if err != nil {
			return false, err
		}
	}
	return len(results) > 0, nil
}

// plainNumber reports whether text is how n is written, which a text such as 007 is not.
func plainNumber(text string, n float64) bool {
	return text == strconv.FormatFloat(n, 'f', -1, 64) || strings.ContainsAny(text, "eE") && text == strconv.FormatFloat(n, 'G', -1, 64)
}
