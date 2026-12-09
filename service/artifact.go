package service

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxArtifactBytes caps the total expanded size of a generated workspace archive.
const maxArtifactBytes = 64 << 20

// tarHeaderCost is charged against the unpack budget for every archive entry.
const tarHeaderCost = 512

// ErrUnsafeArtifact is returned when an archive from the sandbox contains an
// entry that could escape the target directory or create links/devices.
var ErrUnsafeArtifact = errors.New("unsafe entry in generated archive")

// hasDotGit reports whether any component of the slash- or OS-separated path is
// ".git" (case-insensitive). Git metadata from an untrusted archive would let
// hooks and config run code on the trusted side.
func hasDotGit(name string) bool {
	for _, c := range strings.FieldsFunc(filepath.ToSlash(filepath.Clean(name)), func(r rune) bool { return r == '/' }) {
		if strings.EqualFold(c, ".git") {
			return true
		}
	}
	return false
}

// PackDir writes a tar.gz of the regular files and directories under dir, using
// paths relative to dir. Symlinks and other special files are skipped.
func PackDir(dir string, w io.Writer) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if strings.EqualFold(d.Name(), ".git") {
			// never pack git metadata: the unpacker treats it as tampering
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if !mode.IsDir() && !mode.IsRegular() {
			return nil // symlinks, devices, sockets: skipped
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if mode.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !mode.IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return fmt.Errorf("pack %s: %w", dir, err)
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// UnpackTo extracts a tar.gz from an untrusted source into the existing dir.
// Only directories and regular files are allowed, every path must stay inside
// dir, and the total expanded size is capped at maxBytes.
func UnpackTo(r io.Reader, dir string, maxBytes int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("open generated archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read generated archive: %w", err)
		}
		if !filepath.IsLocal(hdr.Name) {
			return fmt.Errorf("%w: %q", ErrUnsafeArtifact, hdr.Name)
		}
		if hasDotGit(hdr.Name) {
			return fmt.Errorf("%w: %q contains .git", ErrUnsafeArtifact, hdr.Name)
		}
		// Charge every entry a fixed header cost so the budget also bounds the
		// entry count (zero-byte files and empty dirs would otherwise be free).
		total += tarHeaderCost
		if total > maxBytes {
			return fmt.Errorf("generated archive too large (limit %d bytes)", maxBytes)
		}
		target := filepath.Join(dir, hdr.Name)
		perm := fs.FileMode(hdr.Mode).Perm()

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, perm|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if total+hdr.Size > maxBytes {
				return fmt.Errorf("generated archive too large (limit %d bytes)", maxBytes)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm|0o600)
			if err != nil {
				return err
			}
			// Bound the copy by the remaining budget, not the declared size.
			n, err := io.Copy(f, io.LimitReader(tr, maxBytes-total+1))
			total += n
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if total > maxBytes {
				return fmt.Errorf("generated archive too large (limit %d bytes)", maxBytes)
			}
			// Apply the mode explicitly so the umask does not strip it.
			if err := os.Chmod(target, perm|0o600); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%w: %q has type %q", ErrUnsafeArtifact, hdr.Name, hdr.Typeflag)
		}
	}
}
