package service

import (
	"errors"
	"strings"
	"testing"
)

type fakeUpload struct {
	order    []string
	closeErr error
}

func (f *fakeUpload) Write(p []byte) (int, error) { return len(p), nil }
func (f *fakeUpload) Close() error                { f.order = append(f.order, "close"); return f.closeErr }

type failingReader struct{ n int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.n > 0 {
		r.n = 0
		return copy(p, "partial"), nil
	}
	return 0, errors.New("source broke")
}

func TestCopyAndFinishAbortsOnReadError(t *testing.T) {
	f := &fakeUpload{}
	abort := func() { f.order = append(f.order, "abort") }
	err := copyAndFinish(f, &failingReader{n: 1}, abort)
	if err == nil || err.Error() != "source broke" {
		t.Fatalf("want copy error, got %v", err)
	}
	if got := strings.Join(f.order, ","); got != "abort,close" {
		t.Errorf("order = %q, want abort before close", got)
	}
}

func TestCopyAndFinishSuccessReturnsCloseError(t *testing.T) {
	closeErr := errors.New("finalize failed")
	f := &fakeUpload{closeErr: closeErr}
	abort := func() { f.order = append(f.order, "abort") }
	if err := copyAndFinish(f, strings.NewReader("data"), abort); err != closeErr {
		t.Fatalf("got %v, want close error", err)
	}
	if got := strings.Join(f.order, ","); got != "close" {
		t.Errorf("order = %q, want close only", got)
	}
}

var _ ObjectStore = (*GCS)(nil)

func TestParseGCSURI(t *testing.T) {
	tests := []struct {
		uri, bucket, object string
		wantErr             bool
	}{
		{"gs://bucket/path/to/obj", "bucket", "path/to/obj", false},
		{"gs://bucket/obj", "bucket", "obj", false},
		{"http://x", "", "", true},
		{"gs://bucket", "", "", true},
		{"gs://bucket/", "", "", true},
		{"gs:///obj", "", "", true},
		{"", "", "", true},
	}
	for _, tt := range tests {
		b, o, err := ParseGCSURI(tt.uri)
		if (err != nil) != tt.wantErr {
			t.Errorf("%q: err=%v wantErr=%v", tt.uri, err, tt.wantErr)
			continue
		}
		if b != tt.bucket || o != tt.object {
			t.Errorf("%q: got (%q,%q), want (%q,%q)", tt.uri, b, o, tt.bucket, tt.object)
		}
	}
}
