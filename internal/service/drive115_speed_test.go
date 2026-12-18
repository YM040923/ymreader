package service

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/nowen-reader/nowen-reader/internal/drive115"
	"github.com/nowen-reader/nowen-reader/internal/store"
)

func speedArchive(t testing.TB, count int, prefix string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i < count; i++ {
		name := fmt.Sprintf("%06d.jpg", i)
		p, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Write([]byte(prefix + name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDrive115DirectoryScopeAndRelease(t *testing.T) {
	var p driveZipPool
	data := speedArchive(t, 2, "a")
	f := store.Drive115File{Account: "1", LibraryID: "d115_a", ComicID: "c115_a", Revision: "r"}
	f.ID, f.Size = "42", int64(len(data))
	borrow := func(f store.Drive115File, data []byte) *driveZipDirectory {
		t.Helper()
		entry, err := p.borrow(f, memoryDriveBook{bytes.NewReader(data)})
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	first := borrow(f, data)
	other := borrow(f, data)
	if first == other {
		t.Fatal("shared a live request")
	}
	p.release(other)
	p.release(first)
	if first.ReaderAt != nil || len(p.idle) != 1 {
		t.Fatal("kept request or duplicate directory")
	}
	second := borrow(f, data)
	if second != first || second.ReaderAt == nil {
		t.Fatal("did not rebind")
	}
	if got, err := second.reader.ExtractEntry("000001.jpg"); err != nil || string(got) != "a000001.jpg" {
		t.Fatal(got, err)
	}
	p.release(second)
	for _, field := range []*string{&f.Account, &f.LibraryID, &f.ID, &f.Revision, &f.SHA1} {
		old := *field
		*field += "x"
		changed := borrow(f, speedArchive(t, 2, "b"))
		got, err := changed.reader.ExtractEntry("000000.jpg")
		if changed == first || err != nil || string(got) != "b000000.jpg" {
			t.Fatal("crossed revision or account", err)
		}
		p.release(changed)
		*field = old
	}
}

func BenchmarkDrive115Directory(b *testing.B) {
	data := speedArchive(b, 60000, "")
	f := store.Drive115File{Account: "a", LibraryID: "d115_demo", ComicID: "c115_demo", Revision: "v1"}
	f.ID, f.Name, f.Size = "42", "demo.cbz", int64(len(data))
	s := &Drive115Service{openBlob: func(context.Context, drive115.FileSpec) (driveBlob, error) {
		return memoryDriveBook{bytes.NewReader(data)}, nil
	}}
	if _, _, err := s.readPage(context.Background(), f, 0, "000000.jpg"); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 1; i <= b.N; i++ {
		name := fmt.Sprintf("%06d.jpg", i%60000)
		got, _, err := s.readPage(context.Background(), f, i, name)
		if err != nil || string(got) != name {
			b.Fatal(name, err)
		}
	}
}
