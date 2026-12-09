package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"time"
)

// RunGenerateJob is the body of the Cloud Run Job: it reads its inputs from
// the environment, generates the project and hands the result to the object
// store. The tarball is uploaded first and result.json last, because the
// CloudRunJobGenerator treats result.json{ok:true} as "the tarball is there".
// Neither the prompt nor the BYOK key is ever included in an error or result.
func RunGenerateJob(ctx context.Context, getenv func(string) string, gen CodeGenerator, store ObjectStore) error {
	projectID, prompt, uri := getenv("PROJECT_ID"), getenv("PROMPT"), getenv("OUTPUT_URI")
	key := getenv("BYOK_ANTHROPIC_API_KEY")
	if projectID == "" {
		return errors.New("PROJECT_ID is required")
	}
	if prompt == "" {
		return errors.New("PROMPT is required")
	}
	if uri == "" {
		return errors.New("OUTPUT_URI is required")
	}
	bucket, prefix, err := ParseGCSURI(uri)
	if err != nil {
		return errors.New("OUTPUT_URI must be gs://bucket/prefix")
	}
	prefix = strings.TrimSuffix(prefix, "/")

	dir, err := gen.GenerateAndTest(ctx, GenerateRequest{ProjectID: projectID, Prompt: prompt, AnthropicAPIKey: key})
	if err != nil {
		res := JobResult{Output: boundJobOutput(err.Error(), key)}
		var ge *GenerationError
		if errors.As(err, &ge) {
			res.Attempts, res.Output = ge.Attempts, boundJobOutput(ge.Output, key)
			err = &GenerationError{Attempts: res.Attempts, Output: res.Output}
		} else {
			err = errors.New(res.Output) // the returned error gets logged: keep the key out of it
		}
		putFailureResult(ctx, store, bucket, prefix, res)
		return err
	}

	if err := putWorkspace(ctx, store, bucket, prefix+"/"+workspaceObject, dir); err != nil {
		res := JobResult{Output: boundJobOutput("upload workspace: "+err.Error(), key)}
		putFailureResult(ctx, store, bucket, prefix, res)
		return fmt.Errorf("upload workspace: %w", err)
	}
	return putResult(ctx, store, bucket, prefix, JobResult{OK: true})
}

// putWorkspace streams the packed dir into the store. A pack failure aborts
// the upload (the reader errors), so a partial tarball is never committed.
func putWorkspace(ctx context.Context, store ObjectStore, bucket, object, dir string) error {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(PackDir(dir, pw)) }()
	err := store.Put(ctx, bucket, object, pr)
	pr.CloseWithError(err) // unblock the packer if Put stopped reading early
	return err
}

// putFailureResult stores a failure result.json, best effort. It must not use
// ctx as is: after SIGTERM that context is already cancelled and the write
// would fail, leaving the controller without a result.
func putFailureResult(ctx context.Context, store ObjectStore, bucket, prefix string, res JobResult) {
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := putResult(fctx, store, bucket, prefix, res); err != nil {
		log.Printf("generate-job: write failure result: %v", err) // the error carries no prompt or key
	}
}

func putResult(ctx context.Context, store ObjectStore, bucket, prefix string, res JobResult) error {
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return store.Put(ctx, bucket, prefix+"/"+resultObject, bytes.NewReader(b))
}
