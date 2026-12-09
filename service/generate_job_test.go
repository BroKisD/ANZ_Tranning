package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeJobGen struct {
	dir string
	err error
	req GenerateRequest
}

func (f *fakeJobGen) GenerateAndTest(_ context.Context, req GenerateRequest) (string, error) {
	f.req = req
	return f.dir, f.err
}
func (f *fakeJobGen) Cleanup(string) error { return nil }

// orderStore records the order of successful Puts and can fail one object.
type orderStore struct {
	*memStore
	order  []string
	failOn string
}

func (o *orderStore) Put(ctx context.Context, bucket, object string, r io.Reader) error {
	if o.failOn != "" && strings.HasSuffix(object, o.failOn) {
		_, _ = io.Copy(io.Discard, r)
		return errors.New("put failed")
	}
	if err := o.memStore.Put(ctx, bucket, object, r); err != nil {
		return err
	}
	o.order = append(o.order, object)
	return nil
}

func jobEnv(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func goodEnv() map[string]string {
	return map[string]string{
		"PROJECT_ID": "p1", "PROMPT": "secret prompt text",
		"OUTPUT_URI": "gs://bkt/p1/a1", "BYOK_ANTHROPIC_API_KEY": "sk-byok-123",
	}
}

func readJobResult(t *testing.T, s *memStore, key string) JobResult {
	t.Helper()
	var res JobResult
	if err := json.Unmarshal(s.objs[key], &res); err != nil {
		t.Fatalf("result: %v", err)
	}
	return res
}

func TestRunGenerateJob_UploadsTarballAndResult(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "b.txt"), []byte("world"), 0o644)
	st := &orderStore{memStore: newMemStore()}

	if err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), &fakeJobGen{dir: dir}, st); err != nil {
		t.Fatal(err)
	}
	if len(st.order) != 2 || st.order[0] != "p1/a1/workspace.tar.gz" || st.order[1] != "p1/a1/result.json" {
		t.Fatalf("order = %v", st.order)
	}
	if res := readJobResult(t, st.memStore, "bkt/p1/a1/result.json"); !res.OK || res.Output != "" {
		t.Fatalf("result = %+v", res)
	}
	out := t.TempDir()
	if err := UnpackTo(bytes.NewReader(st.objs["bkt/p1/a1/workspace.tar.gz"]), out, 1<<20); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[string]string{"a.txt": "hello", "sub/b.txt": "world"} {
		got, err := os.ReadFile(filepath.Join(out, f))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v", f, got, err)
		}
	}
}

func TestRunGenerateJob_FailureUploadsResultAndReturnsError(t *testing.T) {
	long := strings.Repeat("x", outputTailBytes*2) + " leaked sk-byok-123 end"
	gerr := &GenerationError{Attempts: 3, Output: long}
	st := &orderStore{memStore: newMemStore()}

	err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), &fakeJobGen{err: gerr}, st)
	var ge *GenerationError
	if !errors.As(err, &ge) {
		t.Fatalf("err = %v", err)
	}
	if st.has("bkt/p1/a1/workspace.tar.gz") {
		t.Fatal("tarball uploaded on failure")
	}
	res := readJobResult(t, st.memStore, "bkt/p1/a1/result.json")
	if res.OK || res.Attempts != 3 || len(res.Output) > outputTailBytes ||
		strings.Contains(res.Output, "sk-byok-123") || !strings.Contains(res.Output, "[REDACTED]") {
		t.Fatalf("result = ok:%v attempts:%d len:%d", res.OK, res.Attempts, len(res.Output))
	}
}

func TestRunGenerateJob_OtherErrorUploadsRedactedResult(t *testing.T) {
	st := &orderStore{memStore: newMemStore()}
	err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), &fakeJobGen{err: errors.New("boom sk-byok-123")}, st)
	if err == nil || strings.Contains(err.Error(), "sk-byok-123") {
		t.Fatalf("err = %v", err)
	}
	res := readJobResult(t, st.memStore, "bkt/p1/a1/result.json")
	if res.OK || res.Attempts != 0 || strings.Contains(res.Output, "sk-byok-123") || !strings.Contains(res.Output, "boom") {
		t.Fatalf("result = %+v", res)
	}
}

// ctxStore refuses Puts whose context is already cancelled, like the real GCS writer.
type ctxStore struct{ *memStore }

func (c *ctxStore) Put(ctx context.Context, bucket, object string, r io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.memStore.Put(ctx, bucket, object, r)
}

func TestRunGenerateJob_FailureResultWrittenAfterCancellation(t *testing.T) {
	st := &ctxStore{newMemStore()}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // SIGTERM already cancelled the job's context
	err := RunGenerateJob(ctx, jobEnv(goodEnv()), &fakeJobGen{err: errors.New("boom")}, st)
	if err == nil {
		t.Fatal("want an error")
	}
	if !st.has("bkt/p1/a1/result.json") {
		t.Fatal("failure result.json was not stored")
	}
	if res := readJobResult(t, st.memStore, "bkt/p1/a1/result.json"); res.OK || !strings.Contains(res.Output, "boom") {
		t.Fatalf("result = %+v", res)
	}
}

func TestRunGenerateJob_MissingEnv(t *testing.T) {
	for name, mut := range map[string]func(map[string]string){
		"no project": func(m map[string]string) { delete(m, "PROJECT_ID") },
		"no prompt":  func(m map[string]string) { delete(m, "PROMPT") },
		"no output":  func(m map[string]string) { delete(m, "OUTPUT_URI") },
		"bad scheme": func(m map[string]string) { m["OUTPUT_URI"] = "s3://bkt/p1/a1" },
		"no prefix":  func(m map[string]string) { m["OUTPUT_URI"] = "gs://bkt" },
	} {
		t.Run(name, func(t *testing.T) {
			env := goodEnv()
			mut(env)
			st := &orderStore{memStore: newMemStore()}
			gen := &fakeJobGen{dir: t.TempDir()}
			err := RunGenerateJob(context.Background(), jobEnv(env), gen, st)
			if err == nil {
				t.Fatal("want error")
			}
			if strings.Contains(err.Error(), "sk-byok-123") || strings.Contains(err.Error(), "secret prompt") {
				t.Fatalf("error leaks secrets: %v", err)
			}
			if len(st.objs) != 0 || gen.req.ProjectID != "" {
				t.Fatal("work done despite invalid env")
			}
		})
	}
}

func TestRunGenerateJob_PassesBYOKKeyAsRequestKey(t *testing.T) {
	gen := &fakeJobGen{dir: t.TempDir()}
	if err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), gen, &orderStore{memStore: newMemStore()}); err != nil {
		t.Fatal(err)
	}
	if gen.req.ProjectID != "p1" || gen.req.Prompt != "secret prompt text" || gen.req.AnthropicAPIKey != "sk-byok-123" {
		t.Fatalf("req = %+v", gen.req)
	}
}

func TestRunGenerateJob_TarballUploadFailureWritesNoOKResult(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644)
	st := &orderStore{memStore: newMemStore(), failOn: "workspace.tar.gz"}
	if err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), &fakeJobGen{dir: dir}, st); err == nil {
		t.Fatal("want error")
	}
	if st.has("bkt/p1/a1/workspace.tar.gz") {
		t.Fatal("tarball committed")
	}
	if st.has("bkt/p1/a1/result.json") && readJobResult(t, st.memStore, "bkt/p1/a1/result.json").OK {
		t.Fatal("ok result written")
	}
}

func TestRunGenerateJob_PackFailureAbortsUpload(t *testing.T) {
	st := &orderStore{memStore: newMemStore()}
	err := RunGenerateJob(context.Background(), jobEnv(goodEnv()), &fakeJobGen{dir: filepath.Join(t.TempDir(), "missing")}, st)
	if err == nil {
		t.Fatal("want error")
	}
	if st.has("bkt/p1/a1/workspace.tar.gz") {
		t.Fatal("partial tarball committed")
	}
	if st.has("bkt/p1/a1/result.json") && readJobResult(t, st.memStore, "bkt/p1/a1/result.json").OK {
		t.Fatal("ok result written")
	}
}
