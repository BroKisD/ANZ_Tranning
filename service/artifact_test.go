package service_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"anz-training/service"
)

type tarEntry struct {
	hdr  tar.Header
	body string
}

func buildTarGz(t *testing.T, entries []tarEntry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := e.hdr
		h.Size = int64(len(e.body))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestPackUnpack_RoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := filepath.Join(src, "sub", "deep", "run.sh")
	if err := os.WriteFile(run, []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(run, 0o755); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := service.PackDir(src, &buf); err != nil {
		t.Fatalf("PackDir: %v", err)
	}
	dst := t.TempDir()
	if err := service.UnpackTo(&buf, dst, 1<<20); err != nil {
		t.Fatalf("UnpackTo: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "a.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("a.txt = %q, %v", got, err)
	}
	fi, err := os.Stat(filepath.Join(dst, "a.txt"))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("a.txt mode = %v, %v", fi, err)
	}
	fi, err = os.Stat(filepath.Join(dst, "sub", "deep", "run.sh"))
	if err != nil || fi.Mode().Perm() != 0o755 {
		t.Fatalf("run.sh mode = %v, %v", fi, err)
	}
}

func TestUnpack_RejectsTraversal(t *testing.T) {
	for _, name := range []string{"../evil", "/abs", "a/../../evil"} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "out")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			buf := buildTarGz(t, []tarEntry{{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}, body: "x"}})
			err := service.UnpackTo(buf, dir, 1<<20)
			if !errors.Is(err, service.ErrUnsafeArtifact) {
				t.Fatalf("err = %v, want ErrUnsafeArtifact", err)
			}
			if _, statErr := os.Stat(filepath.Join(parent, "evil")); statErr == nil {
				t.Fatal("file written outside dir")
			}
		})
	}
}

func TestUnpack_RejectsLinks(t *testing.T) {
	for name, h := range map[string]tar.Header{
		"symlink":  {Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777},
		"hardlink": {Name: "h", Typeflag: tar.TypeLink, Linkname: "a.txt", Mode: 0o644},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			err := service.UnpackTo(buildTarGz(t, []tarEntry{{hdr: h}}), dir, 1<<20)
			if !errors.Is(err, service.ErrUnsafeArtifact) {
				t.Fatalf("err = %v, want ErrUnsafeArtifact", err)
			}
		})
	}
}

func TestUnpack_SizeCap(t *testing.T) {
	buf := buildTarGz(t, []tarEntry{
		{hdr: tar.Header{Name: "a", Typeflag: tar.TypeReg, Mode: 0o644}, body: strings.Repeat("x", 600)},
		{hdr: tar.Header{Name: "b", Typeflag: tar.TypeReg, Mode: 0o644}, body: strings.Repeat("x", 600)},
	})
	err := service.UnpackTo(buf, t.TempDir(), 1000)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want too large", err)
	}
}

func TestUnpack_HeaderCostCountsAgainstCap(t *testing.T) {
	var files, dirs []tarEntry
	for i := 0; i < 20; i++ {
		name := "f" + strings.Repeat("x", i)
		files = append(files, tarEntry{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644}})
		dirs = append(dirs, tarEntry{hdr: tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755}})
	}
	for name, entries := range map[string][]tarEntry{"zero-byte files": files, "empty dirs": dirs} {
		t.Run(name, func(t *testing.T) {
			err := service.UnpackTo(buildTarGz(t, entries), t.TempDir(), 4096)
			if err == nil || !strings.Contains(err.Error(), "too large") {
				t.Fatalf("err = %v, want too large", err)
			}
		})
	}
}

func TestUnpack_SingleEntryOverCap(t *testing.T) {
	buf := buildTarGz(t, []tarEntry{{hdr: tar.Header{Name: "big", Typeflag: tar.TypeReg, Mode: 0o644}, body: strings.Repeat("x", 5000)}})
	err := service.UnpackTo(buf, t.TempDir(), 4096)
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v, want too large", err)
	}
}

func TestPack_SkipsSymlinks(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "real.txt"), []byte("r"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := service.PackDir(src, &buf); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := service.UnpackTo(&buf, dst, 1<<20); err != nil {
		t.Fatalf("UnpackTo: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "link")); err == nil {
		t.Fatal("symlink was packed")
	}
	if _, err := os.Stat(filepath.Join(dst, "real.txt")); err != nil {
		t.Fatal(err)
	}
}
