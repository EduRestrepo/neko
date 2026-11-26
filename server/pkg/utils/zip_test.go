package utils

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestUnzipBlocksZipSlip(t *testing.T) {
	dir := t.TempDir()
	zipFile := filepath.Join(dir, "evil.zip")

	f, err := os.Create(zipFile)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../../escaped.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("pwn"))
	_ = zw.Close()
	_ = f.Close()

	target := filepath.Join(dir, "out")
	if err := Unzip(zipFile, target); err == nil {
		t.Fatal("Unzip allowed zip-slip entry, want error")
	}
}

func TestUnzipExtractsValidArchive(t *testing.T) {
	dir := t.TempDir()
	zipFile := filepath.Join(dir, "ok.zip")

	f, err := os.Create(zipFile)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("sub/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("hello"))
	_ = zw.Close()
	_ = f.Close()

	target := filepath.Join(dir, "out")
	if err := Unzip(zipFile, target); err != nil {
		t.Fatalf("Unzip failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(target, "sub", "hello.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("got %q (err=%v), want %q", string(got), err, "hello")
	}
}
