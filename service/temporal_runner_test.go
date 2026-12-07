package service_test

import (
	"context"
	"errors"
	"fmt"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/stretchr/testify/mock"

	"anz-training/internal/testutil"
	servicemocks "anz-training/mocks/service"
	"anz-training/model"
	"anz-training/service"
)

func funcName(f any) string { return runtime.FuncForPC(reflect.ValueOf(f).Pointer()).Name() }

func alreadyStarted() error {
	return serviceerror.NewWorkflowExecutionAlreadyStarted("running", "req", "run")
}

func newRunner(t *testing.T, withDeployer bool) (*service.TemporalRunner, *servicemocks.MockWorkflowClient, *testutil.MemStore) {
	t.Helper()
	c, st := servicemocks.NewMockWorkflowClient(t), testutil.NewMemStore()
	var d service.Deployer
	if withDeployer {
		d = servicemocks.NewMockDeployer(t) // the runner only checks it is set; any call is a failure
	}
	return service.NewTemporalRunner(c, st, service.WorkflowConfig{Deploy: withDeployer}, d), c, st
}

// expectExecute expects one ExecuteWorkflow of the named workflow, started the
// way the runner must start it: project id as workflow id, the projects queue,
// and "error when already started" (without it the SDK hides a running workflow).
func expectExecute(c *servicemocks.MockWorkflowClient, id, workflow string, in func(service.ProjectInput) bool) *servicemocks.MockWorkflowClient_ExecuteWorkflow_Call {
	return c.EXPECT().ExecuteWorkflow(mock.Anything,
		mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
			return o.ID == id && o.TaskQueue == service.TaskQueueProjects && o.WorkflowExecutionErrorWhenAlreadyStarted
		}),
		mock.MatchedBy(func(wf any) bool { return strings.HasSuffix(funcName(wf), workflow) }),
		mock.MatchedBy(in))
}

func anyInput(service.ProjectInput) bool { return true }

func expectSignal(c *servicemocks.MockWorkflowClient, id, signal string) *servicemocks.MockWorkflowClient_SignalWorkflow_Call {
	return c.EXPECT().SignalWorkflow(mock.Anything, id, "", signal, nil)
}

func TestRunner_Start_StartsWorkflowWithProjectIDAsWorkflowID(t *testing.T) {
	r, c, _ := newRunner(t, true)
	expectExecute(c, "p1", "ProjectWorkflow", func(in service.ProjectInput) bool {
		return in.ProjectID == "p1" && in.Config.Deploy
	}).Return(nil, nil).Once()
	if err := r.Start("p1"); err != nil {
		t.Fatal(err)
	}
}

func TestRunner_Start_AlreadyStartedMapsToErrAlreadyRunning(t *testing.T) {
	r, c, _ := newRunner(t, false)
	expectExecute(c, "p1", "ProjectWorkflow", anyInput).Return(nil, alreadyStarted()).Once()
	if err := r.Start("p1"); !errors.Is(err, service.ErrAlreadyRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunner_Approve_Guards(t *testing.T) {
	r, c, st := newRunner(t, false)
	ctx := context.Background()
	st.Add(model.Project{ID: "p1", OwnerID: "u1", Status: model.StatusPending})
	if err := r.Approve(ctx, "p1", "u1"); !errors.Is(err, service.ErrNotWaiting) {
		t.Fatalf("pending: %v", err)
	}
	st.Add(model.Project{ID: "p1", OwnerID: "u1", Status: model.StatusWaitingForApproval})
	if err := r.Approve(ctx, "p1", "intruder"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("other owner must see not-found, got %v", err)
	}
	if err := r.Approve(ctx, "nope", "u1"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
	// rejected approvals above must not signal: the mock has no expectation yet, so a call would fail the test
	expectSignal(c, "p1", service.SignalApprove).Return(nil).Once()
	if err := r.Approve(ctx, "p1", "u1"); err != nil {
		t.Fatal(err)
	}

	// the run ended or the server lost it
	expectSignal(c, "p1", service.SignalApprove).Return(serviceerror.NewNotFound("workflow not found")).Once()
	if err := r.Approve(ctx, "p1", "u1"); !errors.Is(err, service.ErrNoPendingRun) {
		t.Fatalf("no workflow: %v", err)
	}
}

func TestRunner_Approve_Twice_IsHarmless(t *testing.T) {
	r, c, st := newRunner(t, false)
	st.Add(model.Project{ID: "p1", OwnerID: "u1", Status: model.StatusWaitingForApproval})
	expectSignal(c, "p1", service.SignalApprove).Return(nil).Twice()
	for i := 0; i < 2; i++ {
		if err := r.Approve(context.Background(), "p1", "u1"); err != nil {
			t.Fatalf("approve #%d: %v", i+1, err)
		}
	}
}

func TestRunner_Redeploy_Refusals(t *testing.T) {
	cases := []struct {
		name, owner, status, step string
		want                      error
	}{
		{"failed before the merge", "u1", model.StatusFailed, model.StepRepoCreated, service.ErrNotRedeployable},
		{"merge itself failed", "u1", model.StatusFailed, model.StepMerging, service.ErrNotRedeployable},
		{"already deploying", "u1", model.StatusDeploying, model.StepBuilding, service.ErrNotRedeployable},
		{"waiting for approval", "u1", model.StatusWaitingForApproval, model.StepTestsPassed, service.ErrNotRedeployable},
		{"someone else's project", "u2", model.StatusSuccess, model.StepDeploying, model.ErrNotFound},
	}
	for _, tc := range cases {
		// no expectations: starting a workflow on a refused redeploy fails the test
		r, _, st := newRunner(t, true)
		st.Add(model.Project{ID: "r1", OwnerID: "u1", Status: tc.status, CurrentStep: tc.step, RepoURL: "https://github.com/acme/x"})
		if err := r.Redeploy(context.Background(), "r1", tc.owner); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	// without a Deployer there is nothing to trigger
	r, _, st := newRunner(t, false)
	st.Add(model.Project{ID: "r1", OwnerID: "u1", Status: model.StatusSuccess, RepoURL: "https://github.com/acme/x"})
	if err := r.Redeploy(context.Background(), "r1", "u1"); !errors.Is(err, service.ErrNotRedeployable) {
		t.Errorf("no deployer: %v", err)
	}
}

func TestRunner_Redeploy_StartsRedeployWorkflow_AlreadyStartedIsErrAlreadyRunning(t *testing.T) {
	r, c, st := newRunner(t, true)
	st.Add(model.Project{ID: "r1", OwnerID: "u1", Status: model.StatusSuccess, CurrentStep: model.StepDeploying, RepoURL: "https://github.com/acme/x"})
	expectExecute(c, "r1", "RedeployWorkflow", anyInput).Return(nil, nil).Once()
	if err := r.Redeploy(context.Background(), "r1", "u1"); err != nil {
		t.Fatal(err)
	}
	if p := st.Get("r1"); p.Status != model.StatusSuccess {
		t.Fatalf("the runner must not change state; the workflow's first activity does: %+v", p)
	}

	expectExecute(c, "r1", "RedeployWorkflow", anyInput).Return(nil, alreadyStarted()).Once()
	if err := r.Redeploy(context.Background(), "r1", "u1"); !errors.Is(err, service.ErrAlreadyRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunner_SignalDeploy_MissingWorkflowIsIgnored(t *testing.T) {
	r, c, _ := newRunner(t, true)
	ctx := context.Background()
	expectSignal(c, "p1", service.SignalDeployResult).Return(nil).Once()
	if err := r.SignalDeploy(ctx, "p1", service.SignalDeployResult); err != nil {
		t.Fatal(err)
	}
	expectSignal(c, "p1", service.SignalDeployResult).Return(serviceerror.NewNotFound("workflow not found")).Once()
	if err := r.SignalDeploy(ctx, "p1", service.SignalDeployResult); err != nil {
		t.Fatalf("a finished workflow must be ignored, got %v", err)
	}
	expectSignal(c, "p1", service.SignalDeployResult).Return(errors.New("connection refused")).Once()
	if err := r.SignalDeploy(ctx, "p1", service.SignalDeployResult); err == nil {
		t.Fatal("other signal errors must be returned")
	}
}

func TestFailureMessage_ReadableForTimeoutsAndApplicationErrors(t *testing.T) {
	hb := fmt.Errorf("activity error: %w", temporal.NewTimeoutError(enumspb.TIMEOUT_TYPE_HEARTBEAT, nil))
	if got := service.FailureMessage(hb); !strings.Contains(got, "stopped responding") || strings.Contains(got, "activity error") {
		t.Fatalf("heartbeat timeout message = %q", got)
	}
	st := fmt.Errorf("activity error: %w", temporal.NewTimeoutError(enumspb.TIMEOUT_TYPE_START_TO_CLOSE, nil))
	if got := service.FailureMessage(st); !strings.Contains(got, "took too long") {
		t.Fatalf("start-to-close timeout message = %q", got)
	}
	app := fmt.Errorf("activity error: %w", temporal.NewApplicationError("create repo: boom", "T"))
	if got := service.FailureMessage(app); got != "create repo: boom" {
		t.Fatalf("application error message = %q", got)
	}
}
