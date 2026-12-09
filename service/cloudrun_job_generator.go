package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"anz-training/helper"
)

const (
	workspaceObject = "workspace.tar.gz"
	resultObject    = "result.json"
	maxResultBytes  = 1 << 20
	// maxStateErrors is how many consecutive State failures end the poll.
	maxStateErrors = 3
)

// JobGeneratorConfig configures a CloudRunJobGenerator.
type JobGeneratorConfig struct {
	Bucket        string
	WorkspaceRoot string        // default defaultWorkspaceRoot
	JobTimeout    time.Duration // default 22m
	PollEvery     time.Duration // default 5s
}

// JobResult is the contract with the generation job: it is written to
// <output>/result.json when the job finishes.
type JobResult struct {
	OK       bool   `json:"ok"`
	Attempts int    `json:"attempts"`
	Output   string `json:"output"`
}

// CloudRunJobGenerator implements CodeGenerator by running generation in a
// Cloud Run Job and exchanging the workspace through an object store.
type CloudRunJobGenerator struct {
	jobs  JobRunner
	store ObjectStore
	cfg   JobGeneratorConfig

	mu       sync.Mutex
	attempts map[string]string // projectID -> latest "<projectID>/<attemptID>" prefix
}

var _ CodeGenerator = (*CloudRunJobGenerator)(nil)

func NewCloudRunJobGenerator(jobs JobRunner, store ObjectStore, cfg JobGeneratorConfig) *CloudRunJobGenerator {
	if cfg.WorkspaceRoot == "" {
		cfg.WorkspaceRoot = defaultWorkspaceRoot
	}
	if cfg.JobTimeout <= 0 {
		cfg.JobTimeout = 22 * time.Minute
	}
	if cfg.PollEvery <= 0 {
		cfg.PollEvery = 5 * time.Second
	}
	return &CloudRunJobGenerator{jobs: jobs, store: store, cfg: cfg, attempts: map[string]string{}}
}

func (g *CloudRunJobGenerator) GenerateAndTest(ctx context.Context, req GenerateRequest) (string, error) {
	if !projectIDRe.MatchString(req.ProjectID) {
		return "", ErrInvalidProjectID
	}
	if p := strings.TrimSpace(req.Prompt); p == "" || len(p) > maxPromptLen {
		return "", ErrInvalidPrompt
	}

	prefix := req.ProjectID + "/" + helper.NewID()
	g.mu.Lock()
	g.attempts[req.ProjectID] = prefix
	g.mu.Unlock()

	env := map[string]string{
		"PROJECT_ID": req.ProjectID,
		"PROMPT":     req.Prompt,
		"OUTPUT_URI": "gs://" + g.cfg.Bucket + "/" + prefix,
	}
	if req.AnthropicAPIKey != "" {
		env["BYOK_ANTHROPIC_API_KEY"] = req.AnthropicAPIKey
	}

	exec, err := g.jobs.Run(ctx, env, g.cfg.JobTimeout)
	if err != nil {
		return "", fmt.Errorf("start generation job: %w", err)
	}

	state, err := g.wait(ctx, exec)
	if err != nil {
		return "", err
	}

	res, err := g.readResult(ctx, prefix)
	if err != nil && !errors.Is(err, ErrObjectNotFound) {
		return "", fmt.Errorf("read job result (execution %s): %w", exec, err)
	}
	if errors.Is(err, ErrObjectNotFound) {
		return "", fmt.Errorf("generation job %s ended %s without a result", exec, state)
	}
	if !res.OK {
		if res.Attempts == 0 {
			// not a check failure (e.g. the generator itself failed): do not claim "0 attempts"
			return "", fmt.Errorf("generation job failed: %s", boundJobOutput(res.Output, req.AnthropicAPIKey))
		}
		return "", &GenerationError{Attempts: res.Attempts, Output: boundJobOutput(res.Output, req.AnthropicAPIKey)}
	}
	if state != JobSucceeded {
		return "", fmt.Errorf("generation job %s ended %s despite an ok result", exec, state)
	}
	return g.fetchWorkspace(ctx, exec, req.ProjectID, prefix)
}

// wait polls the execution until it leaves the running state. On context
// cancellation it cancels the execution (with an uncancelled context).
func (g *CloudRunJobGenerator) wait(ctx context.Context, exec string) (JobState, error) {
	t := time.NewTicker(g.cfg.PollEvery)
	defer t.Stop()
	failures := 0
	for {
		select {
		case <-ctx.Done():
			g.cancelExecution(ctx, exec)
			return 0, ctx.Err()
		case <-t.C:
		}
		st, err := g.jobs.State(ctx, exec)
		if err != nil {
			if ctx.Err() != nil {
				continue // handled by the ctx.Done branch
			}
			failures++
			if failures >= maxStateErrors {
				g.cancelExecution(ctx, exec)
				return 0, fmt.Errorf("poll generation job %s: %w", exec, err)
			}
			continue
		}
		failures = 0
		if st != JobRunning {
			return st, nil
		}
	}
}

// cancelExecution cancels exec using a context that survives ctx's
// cancellation; the result is ignored (best effort).
func (g *CloudRunJobGenerator) cancelExecution(ctx context.Context, exec string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_ = g.jobs.Cancel(cctx, exec)
}

// boundJobOutput redacts the BYOK key from untrusted job output and keeps only
// its last outputTailBytes bytes (as valid UTF-8).
func boundJobOutput(out, key string) string {
	if key != "" {
		out = strings.ReplaceAll(out, key, "[REDACTED]")
	}
	if len(out) > outputTailBytes {
		out = out[len(out)-outputTailBytes:]
		for len(out) > 0 && !utf8.RuneStart(out[0]) {
			out = out[1:]
		}
	}
	return out
}

func (g *CloudRunJobGenerator) readResult(ctx context.Context, prefix string) (JobResult, error) {
	var res JobResult
	rc, err := g.store.Get(ctx, g.cfg.Bucket, prefix+"/"+resultObject)
	if err != nil {
		return res, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxResultBytes))
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return res, fmt.Errorf("decode result.json: %w", err)
	}
	return res, nil
}

// fetchWorkspace downloads and unpacks the artifact into a fresh workspace
// dir, removing the dir again on any error.
func (g *CloudRunJobGenerator) fetchWorkspace(ctx context.Context, exec, projectID, prefix string) (_ string, err error) {
	dir := filepath.Join(g.cfg.WorkspaceRoot, projectID)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(g.cfg.WorkspaceRoot, 0o700); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	rc, err := g.store.Get(ctx, g.cfg.Bucket, prefix+"/"+workspaceObject)
	if err != nil {
		return "", fmt.Errorf("download workspace (execution %s): %w", exec, err)
	}
	defer rc.Close()
	if err := UnpackTo(rc, dir, maxArtifactBytes); err != nil {
		return "", fmt.Errorf("unpack workspace (execution %s): %w", exec, err)
	}
	return dir, nil
}

// Cleanup removes the local workspace and the bucket objects of the project's
// latest attempt. Older attempts are left to the bucket lifecycle rule.
func (g *CloudRunJobGenerator) Cleanup(projectID string) error {
	if !projectIDRe.MatchString(projectID) {
		return ErrInvalidProjectID
	}
	errs := []error{os.RemoveAll(filepath.Join(g.cfg.WorkspaceRoot, projectID))}

	g.mu.Lock()
	prefix, ok := g.attempts[projectID]
	g.mu.Unlock()
	if ok {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, name := range []string{workspaceObject, resultObject} {
			if err := g.store.Delete(ctx, g.cfg.Bucket, prefix+"/"+name); err != nil && !errors.Is(err, ErrObjectNotFound) {
				errs = append(errs, fmt.Errorf("delete %s: %w", name, err))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	g.mu.Lock()
	if g.attempts[projectID] == prefix {
		delete(g.attempts, projectID)
	}
	g.mu.Unlock()
	return nil
}
