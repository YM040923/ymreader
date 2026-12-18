package archive

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"testing"
)

func TestIsGeneratedPDFTextCover(t *testing.T) {
	pdfData, _, err := generateTextCover("book.pdf", "pdf-book")
	if err != nil {
		t.Fatalf("generate PDF text cover: %v", err)
	}
	if !IsPDFPlaceholder(pdfData) {
		t.Fatal("generated PDF fallback was not recognized")
	}

	txtData, _, err := generateTextCover("book.txt", "txt-book")
	if err != nil {
		t.Fatalf("generate TXT text cover: %v", err)
	}
	if IsPDFPlaceholder(txtData) {
		t.Fatal("TXT fallback was incorrectly recognized as PDF fallback")
	}

	var unrelated bytes.Buffer
	if err := png.Encode(&unrelated, image.NewRGBA(image.Rect(0, 0, 400, 560))); err != nil {
		t.Fatalf("encode unrelated PNG: %v", err)
	}
	if IsPDFPlaceholder(unrelated.Bytes()) {
		t.Fatal("unrelated PNG was incorrectly recognized as PDF fallback")
	}
}

func TestThumbnailPDFPlaceholderReplacement(t *testing.T) {
	t.Setenv("DATA_DIR", t.TempDir())
	name := ThumbnailCacheName("pdf")
	placeholder, _, err := generateTextCover("book.pdf", "pdf")
	if err != nil {
		t.Fatal(err)
	}
	flatThumbnail(t, name, string(placeholder))
	pdf := filepath.Join(t.TempDir(), "book.pdf")
	writeJPEGImagePDF(t, pdf, 24, 36)
	data, _, ratio, err := GenerateThumbnail(pdf, "pdf")
	if err != nil || ratio <= 0 || IsPDFPlaceholder(data) {
		t.Fatalf("PDF was not regenerated: ratio=%v err=%v", ratio, err)
	}
	if got, err := ReadThumbnail(name); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("PDF cache not replaced: %v", err)
	}
	if err := SaveThumbnail(name, []byte("manual")); err != nil {
		t.Fatal(err)
	}
	if err := writeThumbnail(name, data, placeholder, false); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadThumbnail(name); err != nil || string(got) != "manual" {
		t.Fatalf("manual cover overwritten: %v", err)
	}
}
