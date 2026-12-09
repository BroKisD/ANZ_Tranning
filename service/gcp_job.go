package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	run "cloud.google.com/go/run/apiv2"
	"cloud.google.com/go/run/apiv2/runpb"
	"google.golang.org/protobuf/types/known/durationpb"
)

// JobState is the coarse lifecycle state of a Cloud Run Job execution.
type JobState int

const (
	JobRunning JobState = iota
	JobSucceeded
	JobFailed
	JobCancelled
)

func (s JobState) String() string {
	switch s {
	case JobRunning:
		return "running"
	case JobSucceeded:
		return "succeeded"
	case JobFailed:
		return "failed"
	case JobCancelled:
		return "cancelled"
	}
	return fmt.Sprintf("JobState(%d)", int(s))
}

// JobRunner starts, inspects and cancels one-off job executions.
type JobRunner interface {
	Run(ctx context.Context, env map[string]string, timeout time.Duration) (execution string, err error)
	State(ctx context.Context, execution string) (JobState, error)
	Cancel(ctx context.Context, execution string) error
}

// CloudRunJobs runs executions of a single Cloud Run Job.
type CloudRunJobs struct {
	jobs       *run.JobsClient
	executions *run.ExecutionsClient
	jobName    string // projects/<p>/locations/<r>/jobs/<j>
}

func NewCloudRunJobs(ctx context.Context, jobName string) (*CloudRunJobs, error) {
	jobs, err := run.NewJobsClient(ctx)
	if err != nil {
		return nil, err
	}
	execs, err := run.NewExecutionsClient(ctx)
	if err != nil {
		jobs.Close()
		return nil, err
	}
	return &CloudRunJobs{jobs: jobs, executions: execs, jobName: jobName}, nil
}

func (c *CloudRunJobs) Close() error {
	return errors.Join(c.jobs.Close(), c.executions.Close())
}

// Run starts an execution and returns its resource name as soon as it is
// known, without waiting for the execution to finish.
func (c *CloudRunJobs) Run(ctx context.Context, env map[string]string, timeout time.Duration) (string, error) {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vars := make([]*runpb.EnvVar, 0, len(keys))
	for _, k := range keys {
		vars = append(vars, &runpb.EnvVar{Name: k, Values: &runpb.EnvVar_Value{Value: env[k]}})
	}
	op, err := c.jobs.RunJob(ctx, &runpb.RunJobRequest{
		Name: c.jobName,
		Overrides: &runpb.RunJobRequest_Overrides{
			ContainerOverrides: []*runpb.RunJobRequest_Overrides_ContainerOverride{{Env: vars}},
			TaskCount:          1,
			Timeout:            durationpb.New(timeout),
		},
	})
	if err != nil {
		return "", err
	}
	md, err := op.Metadata()
	if err != nil {
		return "", err
	}
	if md.GetName() == "" {
		return "", errors.New("run job: operation metadata has no execution name")
	}
	return md.GetName(), nil
}

func (c *CloudRunJobs) State(ctx context.Context, execution string) (JobState, error) {
	e, err := c.executions.GetExecution(ctx, &runpb.GetExecutionRequest{Name: execution})
	if err != nil {
		return JobRunning, err
	}
	return executionState(e), nil
}

func (c *CloudRunJobs) Cancel(ctx context.Context, execution string) error {
	_, err := c.executions.CancelExecution(ctx, &runpb.CancelExecutionRequest{Name: execution})
	return err
}

// executionState maps an execution to a JobState. Without a terminal
// "Completed" condition the execution is still running.
func executionState(e *runpb.Execution) JobState {
	for _, cond := range e.GetConditions() {
		if cond.GetType() != "Completed" {
			continue
		}
		switch cond.GetState() {
		case runpb.Condition_CONDITION_SUCCEEDED:
			return JobSucceeded
		case runpb.Condition_CONDITION_FAILED:
			if e.GetCancelledCount() > 0 {
				return JobCancelled
			}
			return JobFailed
		}
	}
	return JobRunning
}
