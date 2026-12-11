package documents

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

type xlsxPatchPackage struct {
	reader   *zip.ReadCloser
	manifest document.XLSXPackageManifest
	shared   []xlsxSharedString
	workbook []byte
}

func openXLSXPatchPackage(path string) (*xlsxPatchPackage, error) {
	manifest, err := document.InspectXLSXPackage(path)
	if err != nil {
		return nil, err
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return nil, xlsxPatchError(document.CodeParseFailed, err.Error())
	}
	pkg := &xlsxPatchPackage{reader: reader, manifest: manifest}
	if raw, ok, err := pkg.part("xl/sharedStrings.xml"); err != nil {
		reader.Close()
		return nil, err
	} else if ok {
		if pkg.shared, err = parseXLSXSharedStrings(raw); err != nil {
			reader.Close()
			return nil, err
		}
	}
	if pkg.workbook, _, err = pkg.part("xl/workbook.xml"); err != nil {
		reader.Close()
		return nil, err
	}
	return pkg, nil
}

func (p *xlsxPatchPackage) Close() { _ = p.reader.Close() }

func (p *xlsxPatchPackage) part(name string) ([]byte, bool, error) {
	for _, file := range p.reader.File {
		if strings.TrimPrefix(file.Name, "/") != name {
			continue
		}
		handle, err := file.Open()
		if err != nil {
			return nil, true, xlsxPatchError(document.CodeParseFailed, err.Error())
		}
		defer handle.Close()
		raw, err := io.ReadAll(io.LimitReader(handle, 256<<20))
		if err != nil {
			return nil, true, xlsxPatchError(document.CodeParseFailed, err.Error())
		}
		return raw, true, nil
	}
	return nil, false, nil
}

func (p *xlsxPatchPackage) sheetPart(name string) (string, string, error) {
	for sheet, part := range p.manifest.SheetParts {
		if strings.EqualFold(strings.TrimSpace(sheet), strings.TrimSpace(name)) {
			return sheet, part, nil
		}
	}
	return "", "", xlsxPatchError(document.CodeTargetNotFound, "sheet not found: "+name)
}

// write copies every entry unchanged except the replaced parts.
func (p *xlsxPatchPackage) write(outputPath string, replaced map[string][]byte) error {
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(outputPath), ".sparkclaw-xlsx-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	writer := zip.NewWriter(temp)
	for _, file := range p.reader.File {
		raw, ok := replaced[strings.TrimPrefix(file.Name, "/")]
		if !ok {
			if err := writer.Copy(file); err != nil {
				temp.Close()
				return err
			}
			continue
		}
		header := file.FileHeader
		header.Method = zip.Deflate
		header.CompressedSize64, header.UncompressedSize64, header.CRC32 = 0, 0, 0
		header.Extra = nil
		entry, err := writer.CreateHeader(&header)
		if err != nil {
			temp.Close()
			return err
		}
		if _, err := entry.Write(raw); err != nil {
			temp.Close()
			return err
		}
	}
	if err := writer.SetComment(p.reader.Comment); err != nil {
		temp.Close()
		return err
	}
	if err := writer.Close(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, outputPath)
}

var xlsxDefinedNamePattern = regexp.MustCompile(`<(?:[A-Za-z0-9_]+:)?definedName[\s>]`)

func (p *xlsxPatchPackage) structuralGuard(sheet *xlsxPatchSheet) error {
	if sheet.hasAutoFilter {
		return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion is not verified for worksheets with filters")
	}
	if xlsxDefinedNamePattern.Match(p.workbook) {
		return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion is not verified for workbooks with defined names")
	}
	for _, row := range sheet.rows {
		if !row.explicitIndex || row.implicitCellRef {
			return xlsxPatchError(document.CodeMutationUnsupported, "XLSX row insertion or deletion requires explicit row and cell references")
		}
	}
	return nil
}
