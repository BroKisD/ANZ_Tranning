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
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

type memStore struct {
	mu   sync.Mutex
	objs map[string][]byte
}

func newMemStore() *memStore { return &memStore{objs: map[string][]byte{}} }

func (m *memStore) Put(_ context.Context, bucket, object string, r io.Reader) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objs[bucket+"/"+object] = b
	return nil
}

func (m *memStore) Get(_ context.Context, bucket, object string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.objs[bucket+"/"+object]
	if !ok {
		return nil, ErrObjectNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memStore) Delete(_ context.Context, bucket, object string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := bucket + "/" + object
	if _, ok := m.objs[k]; !ok {
		return ErrObjectNotFound
	}
	delete(m.objs, k)
	return nil
}

func (m *memStore) has(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.objs[key]
	return ok
}

type fakeJobs struct {
	store  *memStore
	bucket string

	runningPolls int      // State reports running this many times first
	final        JobState // terminal state
	files        map[string]string
	result       *JobResult // written to result.json when non-nil
	writeTar     bool
	rawTar       []byte // written as the tarball when non-nil (overrides writeTar)
	rawResult    []byte // written as result.json when non-nil (overrides result)

	mu           sync.Mutex
	runCalls     int
	envs         []map[string]string
	timeouts     []time.Duration
	polls        int
	cancelCalls  int
	cancelCtxErr error
	stateErr     error // returned forever when set
	stateErrs    int   // first N State calls fail
	stateCalls   int
}

func (f *fakeJobs) Run(_ context.Context, env map[string]string, timeout time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runCalls++
	cp := map[string]string{}
	for k, v := range env {
		cp[k] = v
	}
	f.envs = append(f.envs, cp)
	f.timeouts = append(f.timeouts, timeout)
	prefix := strings.TrimPrefix(env["OUTPUT_URI"], "gs://"+f.bucket+"/")
	if f.writeTar {
		src, _ := os.MkdirTemp("", "fakejob")
		defer os.RemoveAll(src)
		for name, content := range f.files {
			p := filepath.Join(src, name)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			_ = os.WriteFile(p, []byte(content), 0o644)
		}
		var buf bytes.Buffer
		if err := PackDir(src, &buf); err != nil {
			return "", err
		}
		_ = f.store.Put(context.Background(), f.bucket, prefix+"/workspace.tar.gz", &buf)
	}
	if f.rawTar != nil {
		_ = f.store.Put(context.Background(), f.bucket, prefix+"/workspace.tar.gz", bytes.NewReader(f.rawTar))
	}
	if f.rawResult != nil {
		_ = f.store.Put(context.Background(), f.bucket, prefix+"/result.json", bytes.NewReader(f.rawResult))
	}
	if f.result != nil {
		b, _ := json.Marshal(f.result)
		_ = f.store.Put(context.Background(), f.bucket, prefix+"/result.json", bytes.NewReader(b))
	}
	return "executions/exec-" + prefix, nil
}

func (f *fakeJobs) State(_ context.Context, _ string) (JobState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stateCalls++
	if f.stateErr != nil {
		return JobRunning, f.stateErr
	}
	if f.stateCalls <= f.stateErrs {
		return JobRunning, errors.New("transient")
	}
	f.polls++
	if f.polls <= f.runningPolls {
		return JobRunning, nil
	}
	return f.final, nil
}

func (f *fakeJobs) Cancel(ctx context.Context, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelCalls++
	f.cancelCtxErr = ctx.Err()
	return nil
}

func newTestGen(t *testing.T, f *fakeJobs) (*CloudRunJobGenerator, *memStore, string) {
	t.Helper()
	store := newMemStore()
	f.store = store
	f.bucket = "bkt"
	root := t.TempDir()
	g := NewCloudRunJobGenerator(f, store, JobGeneratorConfig{
		Bucket: "bkt", WorkspaceRoot: root, PollEvery: time.Millisecond,
	})
	return g, store, root
}

func okJob() *fakeJobs {
	return &fakeJobs{
		final: JobSucceeded, writeTar: true,
		files:  map[string]string{"main.go": "package main", "sub/a.txt": "hi"},
		result: &JobResult{OK: true, Attempts: 1},
	}
}

func TestGenerate_Success(t *testing.T) {
	f := okJob()
	f.runningPolls = 2
	g, _, root := newTestGen(t, f)
	dir, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "make it", AnthropicAPIKey: "sk-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(root, "proj1") {
		t.Fatalf("dir = %q", dir)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "sub/a.txt")); err != nil || string(b) != "hi" {
		t.Fatalf("file: %q %v", b, err)
	}
	env := f.envs[0]
	if env["PROJECT_ID"] != "proj1" || env["PROMPT"] != "make it" || env["BYOK_ANTHROPIC_API_KEY"] != "sk-secret" ||
		!strings.HasPrefix(env["OUTPUT_URI"], "gs://bkt/proj1/") {
		t.Fatalf("env = %v", env)
	}
	if f.timeouts[0] != 22*time.Minute {
		t.Fatalf("timeout = %v", f.timeouts[0])
	}
}

func TestGenerate_NoKeyOmitsBYOKEnv(t *testing.T) {
	f := okJob()
	g, _, _ := newTestGen(t, f)
	if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.envs[0]["BYOK_ANTHROPIC_API_KEY"]; ok {
		t.Fatal("BYOK env present without key")
	}
}

func TestGenerate_InvalidInputStartsNoJob(t *testing.T) {
	f := okJob()
	g, _, _ := newTestGen(t, f)
	if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "../x", Prompt: "x"}); !errors.Is(err, ErrInvalidProjectID) {
		t.Fatalf("err = %v", err)
	}
	if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "  "}); !errors.Is(err, ErrInvalidPrompt) {
		t.Fatalf("err = %v", err)
	}
	if f.runCalls != 0 {
		t.Fatal("Run was called")
	}
}

func TestGenerate_JobFailedWithResult(t *testing.T) {
	f := &fakeJobs{final: JobFailed, result: &JobResult{OK: false, Attempts: 3, Output: "x"}}
	g, _, root := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"})
	var ge *GenerationError
	if !errors.As(err, &ge) || ge.Attempts != 3 || ge.Output != "x" {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(filepath.Join(root, "proj1")); !os.IsNotExist(serr) {
		t.Fatal("workspace dir left behind")
	}
}

func TestGenerate_ZeroAttemptFailureIsPlainError(t *testing.T) {
	f := &fakeJobs{final: JobFailed, result: &JobResult{OK: false, Output: "claude generate: boom sk-secret"}}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x", AnthropicAPIKey: "sk-secret"})
	var ge *GenerationError
	if err == nil || errors.As(err, &ge) {
		t.Fatalf("err = %v (%T), want a plain error", err, err)
	}
	if !strings.Contains(err.Error(), "generation job failed: claude generate: boom") || strings.Contains(err.Error(), "sk-secret") ||
		strings.Contains(err.Error(), "after 0 attempts") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerate_OKResultWithBadTarballLeavesNoDir(t *testing.T) {
	for name, f := range map[string]*fakeJobs{
		"missing tarball": {final: JobSucceeded, result: &JobResult{OK: true, Attempts: 1}},
		"garbled tarball": {final: JobSucceeded, result: &JobResult{OK: true, Attempts: 1}, rawTar: []byte("not a gzip stream")},
	} {
		t.Run(name, func(t *testing.T) {
			g, _, root := newTestGen(t, f)
			_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"})
			if err == nil {
				t.Fatal("want an error")
			}
			if _, serr := os.Stat(filepath.Join(root, "proj1")); !os.IsNotExist(serr) {
				t.Fatalf("workspace dir left behind (stat err = %v)", serr)
			}
		})
	}
}

func TestGenerate_GarbledResultNamesExecution(t *testing.T) {
	f := &fakeJobs{final: JobSucceeded, rawResult: []byte("{not json")}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "decode result.json") || !strings.Contains(err.Error(), "executions/exec-proj1/") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerate_MissingTarballErrorNamesExecution(t *testing.T) {
	f := &fakeJobs{final: JobSucceeded, result: &JobResult{OK: true, Attempts: 1}}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "download workspace") || !strings.Contains(err.Error(), "executions/exec-proj1/") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerate_JobFailedNoResult(t *testing.T) {
	f := &fakeJobs{final: JobFailed}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x", AnthropicAPIKey: "sk-secret"})
	if err == nil || !strings.Contains(err.Error(), "executions/exec-proj1/") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "sk-secret") {
		t.Fatal("key leaked")
	}
}

func TestGenerate_FreshPrefixPerCall(t *testing.T) {
	f := okJob()
	g, _, _ := newTestGen(t, f)
	for i := 0; i < 2; i++ {
		if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if f.envs[0]["OUTPUT_URI"] == f.envs[1]["OUTPUT_URI"] {
		t.Fatal("same OUTPUT_URI reused")
	}
}

func TestGenerate_CancelsExecutionOnContextCancel(t *testing.T) {
	f := &fakeJobs{final: JobRunning}
	f.runningPolls = 1 << 30
	g, _, _ := newTestGen(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(5 * time.Millisecond)
		cancel()
	}()
	_, err := g.GenerateAndTest(ctx, GenerateRequest{ProjectID: "proj1", Prompt: "x"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelCalls != 1 || f.cancelCtxErr != nil {
		t.Fatalf("cancelCalls=%d ctxErr=%v", f.cancelCalls, f.cancelCtxErr)
	}
}

func TestGenerate_StateErrorReturned(t *testing.T) {
	f := &fakeJobs{stateErr: errors.New("boom")}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cancelCalls != 1 || f.cancelCtxErr != nil {
		t.Fatalf("cancelCalls=%d ctxErr=%v", f.cancelCalls, f.cancelCtxErr)
	}
	if f.stateCalls != maxStateErrors {
		t.Fatalf("stateCalls=%d", f.stateCalls)
	}
}

func TestGenerate_TransientStateErrorTolerated(t *testing.T) {
	f := okJob()
	f.stateErrs = 1
	g, _, _ := newTestGen(t, f)
	if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	if f.cancelCalls != 0 {
		t.Fatal("cancelled despite recovery")
	}
}

func TestBoundJobOutput(t *testing.T) {
	if got := boundJobOutput("hello sk-secret!", "sk-secret"); got != "hello [REDACTED]!" {
		t.Fatalf("got %q", got)
	}
	if got := boundJobOutput("plain", ""); got != "plain" {
		t.Fatalf("got %q", got)
	}
	big := strings.Repeat("a", 500000) + "sk-secret" + strings.Repeat("é", 100000) + "END"
	got := boundJobOutput(big, "sk-secret")
	if strings.Contains(got, "sk-secret") || len(got) > outputTailBytes || !strings.HasSuffix(got, "END") || !utf8.ValidString(got) {
		t.Fatalf("bad bound: len=%d valid=%v", len(got), utf8.ValidString(got))
	}
}

func TestGenerate_OversizedOutputRedactedAndBounded(t *testing.T) {
	out := "sk-secret" + strings.Repeat("z", 200000) + "sk-secret tail"
	f := &fakeJobs{final: JobFailed, result: &JobResult{Attempts: 2, Output: out}}
	g, _, _ := newTestGen(t, f)
	_, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x", AnthropicAPIKey: "sk-secret"})
	var ge *GenerationError
	if !errors.As(err, &ge) || strings.Contains(err.Error(), "sk-secret") || len(ge.Output) > outputTailBytes || !strings.HasSuffix(ge.Output, "[REDACTED] tail") {
		t.Fatalf("err len=%d", len(err.Error()))
	}
}

func TestCleanup_RemovesWorkspaceAndBucketObjects(t *testing.T) {
	f := okJob()
	g, store, root := newTestGen(t, f)
	if _, err := g.GenerateAndTest(context.Background(), GenerateRequest{ProjectID: "proj1", Prompt: "x"}); err != nil {
		t.Fatal(err)
	}
	prefix := strings.TrimPrefix(f.envs[0]["OUTPUT_URI"], "gs://")
	if !store.has(prefix+"/workspace.tar.gz") || !store.has(prefix+"/result.json") {
		t.Fatal("objects missing before cleanup")
	}
	if err := g.Cleanup("proj1"); err != nil {
		t.Fatal(err)
	}
	if store.has(prefix+"/workspace.tar.gz") || store.has(prefix+"/result.json") {
		t.Fatal("objects remain")
	}
	if _, err := os.Stat(filepath.Join(root, "proj1")); !os.IsNotExist(err) {
		t.Fatal("dir remains")
	}
	// second cleanup (unknown project, missing objects) is fine
	if err := g.Cleanup("proj1"); err != nil {
		t.Fatal(err)
	}
}
