package service_test

import (
	"anz-training/internal/testutil"
	"context"
	"errors"
	"testing"

	"go.uber.org/mock/gomock"

	"anz-training/model"
	"anz-training/service"
)

// fakeDispatcher records the one workflow dispatch; WorkflowDispatcher has a single
// method, so a hand-written fake is simpler than a generated mock.
type fakeDispatcher struct {
	gh                 model.GitHubCreds
	repoURL, file, ref string
	calls              int
	err                error
}

func (d *fakeDispatcher) DispatchWorkflow(_ context.Context, gh model.GitHubCreds, repoURL, file, ref string) error {
	d.gh, d.repoURL, d.file, d.ref = gh, repoURL, file, ref
	d.calls++
	return d.err
}

func TestCloudRunDeployer_PrepareOrder(t *testing.T) {
	b := service.NewMockGCPBinder(gomock.NewController(t))
	ensure := b.EXPECT().EnsureBase(gomock.Any()).Return(nil)
	b.EXPECT().BindRepo(gomock.Any(), "acme", "my-app-1a2b").Return(testutil.GCPCreds, nil).After(ensure)
	d := service.NewCloudRunDeployer(b, &fakeDispatcher{})
	got, err := d.Prepare(context.Background(), service.DeployTarget{ProjectID: "p1", ServiceName: "my-app-1a2b", RepoOwner: "acme", RepoName: "my-app-1a2b"})
	if err != nil || got != testutil.GCPCreds {
		t.Fatalf("creds = %+v, %v", got, err)
	}
}

func TestCloudRunDeployer_PrepareStopsWhenEnsureBaseFails(t *testing.T) {
	b := service.NewMockGCPBinder(gomock.NewController(t))
	b.EXPECT().EnsureBase(gomock.Any()).Return(errors.New("boom")) // BindRepo has no expectation: calling it fails the test
	d := service.NewCloudRunDeployer(b, &fakeDispatcher{})
	if _, err := d.Prepare(context.Background(), service.DeployTarget{RepoOwner: "acme", RepoName: "x"}); err == nil {
		t.Fatal("EnsureBase error must fail Prepare")
	}
}

func TestCloudRunDeployer_Trigger(t *testing.T) {
	disp := &fakeDispatcher{}
	d := service.NewCloudRunDeployer(service.NewMockGCPBinder(gomock.NewController(t)), disp)
	if err := d.Trigger(context.Background(), ghCreds, "https://github.com/acme/repo"); err != nil {
		t.Fatal(err)
	}
	if disp.gh != ghCreds || disp.repoURL != "https://github.com/acme/repo" || disp.file != "deploy.yml" || disp.ref != "main" {
		t.Fatalf("dispatch = %+v", disp)
	}
}
