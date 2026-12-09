package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"cloud.google.com/go/storage"
)

// ErrObjectNotFound is returned by Get (and Delete) when the object is missing.
var ErrObjectNotFound = errors.New("object not found")

// ObjectStore is the minimal blob store used to hand workspaces around.
type ObjectStore interface {
	Put(ctx context.Context, bucket, object string, r io.Reader) error
	Get(ctx context.Context, bucket, object string) (io.ReadCloser, error)
	Delete(ctx context.Context, bucket, object string) error
}

// GCS is an ObjectStore backed by Google Cloud Storage.
type GCS struct {
	client *storage.Client
}

func NewGCS(ctx context.Context) (*GCS, error) {
	c, err := storage.NewClient(ctx)
	if err != nil {
		return nil, err
	}
	return &GCS{client: c}, nil
}

func (g *GCS) Close() error { return g.client.Close() }

func (g *GCS) Put(ctx context.Context, bucket, object string, r io.Reader) error {
	// Cancelling the writer's context before Close aborts the upload instead of
	// committing a truncated object. On success Close has already returned, so
	// the deferred cancel cannot affect the finished write.
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := g.client.Bucket(bucket).Object(object).NewWriter(wctx)
	return copyAndFinish(w, r, cancel)
}

// copyAndFinish streams r into w. If reading fails it calls abort before
// Close so the upload is discarded, and returns the copy error. Otherwise it
// returns Close's error.
func copyAndFinish(w io.WriteCloser, r io.Reader, abort func()) error {
	if _, err := io.Copy(w, r); err != nil {
		abort()
		w.Close()
		return err
	}
	return w.Close()
}

func (g *GCS) Get(ctx context.Context, bucket, object string) (io.ReadCloser, error) {
	rc, err := g.client.Bucket(bucket).Object(object).NewReader(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil, ErrObjectNotFound
		}
		return nil, err
	}
	return rc, nil
}

func (g *GCS) Delete(ctx context.Context, bucket, object string) error {
	err := g.client.Bucket(bucket).Object(object).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return ErrObjectNotFound
	}
	return err
}

// ParseGCSURI splits gs://bucket/path into bucket and object; both must be non-empty.
func ParseGCSURI(uri string) (bucket, object string, err error) {
	rest, ok := strings.CutPrefix(uri, "gs://")
	if !ok {
		return "", "", fmt.Errorf("invalid GCS URI %q: want gs://bucket/object", uri)
	}
	bucket, object, _ = strings.Cut(rest, "/")
	if bucket == "" || object == "" {
		return "", "", fmt.Errorf("invalid GCS URI %q: want gs://bucket/object", uri)
	}
	return bucket, object, nil
}
