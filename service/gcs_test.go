package service

import "testing"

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
