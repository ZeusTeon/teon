package main

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnonymousArchiveUsesOnlyManifestFiles(t *testing.T) {
	dir := t.TempDir()
	put := func(name, data string) string {
		t.Helper()
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	put("up.sh", "exit 0")
	put("owner.private.md", "local")
	put("sample.go", "private_"+"key")
	manifest := put("files", "up.sh\n")
	dest := filepath.Join(dir, "teon.tar.gz")
	if err := pack(dir, dest, manifest); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	h, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if h.Name != "teon/up.sh" || h.Mode != 0755 || h.Uid != 0 || h.Gid != 0 ||
		h.Uname != "" || h.Gname != "" || h.ModTime.Unix() != 0 || len(h.PAXRecords) > 0 {
		t.Fatalf("unexpected metadata: %+v", h)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatal("unlisted files entered the archive")
	}
	put("sample.go", `{"private_key":"`+strings.Repeat("a", 64)+`"}`)
	put("seed.json", `{"mldsa65_seed":"`+strings.Repeat("b", 64)+`"}`)
	for _, path := range []string{"owner.private.md", "sample.go", "seed.json", "../up.sh", "up.sh\nup.sh"} {
		if err := pack(dir, dest, put("files", path)); err == nil {
			t.Errorf("unsafe manifest accepted: %s", path)
		}
	}
}
