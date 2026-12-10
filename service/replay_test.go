package service_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/api/temporalproto"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	"anz-training/service"
)

// Replay tests guard in-flight workflows across deployments.
//
// A run can wait 24h for approval, and a deploy replaces the worker mid-wait.
// The new worker rebuilds the run by replaying its recorded history against the
// NEW workflow code. If the code now issues different commands (a step added,
// removed or reordered), replay fails with a non-determinism error and the run
// is stuck. These tests replay histories recorded from earlier code, so such a
// change fails CI instead of failing in production.
//
// Histories live in testdata/histories. Re-record them ONLY after versioning a
// change (workflow.GetVersion) and wanting a new baseline. Recording needs a
// Temporal server (for example the one in docker-compose.yml):
//
//	RECORD_HISTORIES=1 TEMPORAL_ADDRESS=localhost:7233 go test ./service -run TestRecordHistories

const historyDir = "testdata/histories"

func TestReplayRecordedHistories(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(historyDir, "*.json"))
	require.NoError(t, err)
	if len(files) == 0 {
		t.Skip("no recorded histories yet; see the comment at the top of this file")
	}
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			r := worker.NewWorkflowReplayer()
			r.RegisterWorkflow(service.ProjectWorkflow)
			r.RegisterWorkflow(service.RedeployWorkflow)
			require.NoError(t, r.ReplayWorkflowHistoryFromJSONFile(nil, f))
		})
	}
}

// ---- recording (needs a Temporal server; skipped unless asked) ----

type stubs struct{}

func (stubs) ClaimProject(context.Context, string) (bool, error) { return true, nil }
func (stubs) PrepareAndCreateRepo(context.Context, service.CreateRepoInput) (string, error) {
	return "repo", nil
}
func (stubs) UpdateProject(context.Context, service.UpdateInput) error { return nil }
func (stubs) MergePR(context.Context, string) (time.Time, error) {
	return time.Unix(1_700_000_000, 0).UTC(), nil
}
func (stubs) WatchDeploy(context.Context, service.WatchInput) error { return nil }
func (stubs) ClaimRedeploy(context.Context, string) (bool, error)   { return true, nil }
func (stubs) TriggerDeploy(context.Context, string) (time.Time, error) {
	return time.Unix(1_700_000_000, 0).UTC(), nil
}
func (stubs) FailDeploy(context.Context, service.FailInput) error { return nil }
func (stubs) MarkFailed(context.Context, service.FailInput) error { return nil }

func TestRecordHistories(t *testing.T) {
	if os.Getenv("RECORD_HISTORIES") == "" {
		t.Skip("set RECORD_HISTORIES=1 to re-record the replay baselines")
	}
	addr := os.Getenv("TEMPORAL_ADDRESS")
	if addr == "" {
		addr = "localhost:7233"
	}
	ctx := context.Background()
	c, err := client.Dial(client.Options{HostPort: addr})
	require.NoError(t, err)
	defer c.Close()

	// unique queues and IDs so a reused dev server never mixes runs
	suffix := time.Now().Format("150405")
	mainQ, genQ := service.TaskQueueProjects, service.TaskQueueGenerate
	w := worker.New(c, mainQ, worker.Options{})
	w.RegisterWorkflow(service.ProjectWorkflow)
	w.RegisterWorkflow(service.RedeployWorkflow)
	w.RegisterActivity(&stubs{})
	gw := worker.New(c, genQ, worker.Options{})
	gw.RegisterActivityWithOptions(func(context.Context, service.GenerateInput) (string, error) {
		return "https://github.com/x/y/pull/1", nil
	}, activity.RegisterOptions{Name: "GenerateAndOpenPR"})
	require.NoError(t, w.Start())
	require.NoError(t, gw.Start())
	defer w.Stop()
	defer gw.Stop()

	in := service.ProjectInput{ProjectID: "p", Config: service.WorkflowConfig{DeployTimeout: time.Hour}}
	start := func(id string, wf any) client.WorkflowRun {
		run, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id + "-" + suffix, TaskQueue: mainQ}, wf, in)
		require.NoError(t, err)
		return run
	}
	events := func(run client.WorkflowRun) []*historypb.HistoryEvent {
		var out []*historypb.HistoryEvent
		it := c.GetWorkflowHistory(ctx, run.GetID(), run.GetRunID(), false, enumspb.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		for it.HasNext() {
			e, err := it.Next()
			require.NoError(t, err)
			out = append(out, e)
		}
		return out
	}
	// waitFor blocks until the history holds n events of this type.
	waitFor := func(run client.WorkflowRun, et enumspb.EventType, n int) {
		require.Eventually(t, func() bool {
			got := 0
			for _, e := range events(run) {
				if e.EventType == et {
					got++
				}
			}
			return got >= n
		}, 30*time.Second, 100*time.Millisecond)
	}
	save := func(name string, run client.WorkflowRun) {
		b, err := temporalproto.CustomJSONMarshalOptions{Indent: "  "}.Marshal(&historypb.History{Events: events(run)})
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(historyDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(historyDir, name+".json"), b, 0o644))
	}

	// 1. paused at the approval gate: the run a deploy is most likely to catch (up to 24h)
	run := start("project", service.ProjectWorkflow)
	waitFor(run, enumspb.EVENT_TYPE_TIMER_STARTED, 1)
	save("project_waiting_for_approval", run)

	// 2. approved and merged, now waiting for the deploy webhook (timer #2)
	require.NoError(t, c.SignalWorkflow(ctx, run.GetID(), "", service.SignalApprove, nil))
	waitFor(run, enumspb.EVENT_TYPE_TIMER_STARTED, 2)
	save("project_waiting_for_deploy", run)

	// 3. finished
	require.NoError(t, c.SignalWorkflow(ctx, run.GetID(), "", service.SignalDeployResult, nil))
	require.NoError(t, run.Get(ctx, nil))
	save("project_completed", run)

	// 4. redeploy, finished
	rd := start("redeploy", service.RedeployWorkflow)
	waitFor(rd, enumspb.EVENT_TYPE_TIMER_STARTED, 1)
	require.NoError(t, c.SignalWorkflow(ctx, rd.GetID(), "", service.SignalDeployResult, nil))
	require.NoError(t, rd.Get(ctx, nil))
	save("redeploy_completed", rd)
}
