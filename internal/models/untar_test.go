package models

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func tgz(t *testing.T, entries []tar.Header) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = 1
		}
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			w.Write([]byte("x"))
		}
	}
	w.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "a.tgz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUntar(t *testing.T) {
	dir := t.TempDir()
	// The layout of the ONNX Runtime release: a version link ahead of its target.
	err := untar(tgz(t, []tar.Header{
		{Name: "rt/lib/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "rt/lib/lib.so", Typeflag: tar.TypeSymlink, Linkname: "lib.so.1"},
		{Name: "rt/lib/lib.so.1", Typeflag: tar.TypeReg, Mode: 0o755},
	}), dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "rt/lib/lib.so"))
	if err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("link target %v %v", st, err)
	}
	for name, bad := range map[string][]tar.Header{
		"a path that leaves": {{Name: "../x", Typeflag: tar.TypeReg}},
		"a link that leaves": {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "../x"}},
		"an absolute link":   {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}},
		"a link to parent":   {{Name: "l", Typeflag: tar.TypeSymlink, Linkname: ".."}},
	} {
		if err := untar(tgz(t, bad), t.TempDir()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
