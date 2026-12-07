package service_test

import (
	"anz-training/internal/testutil"
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"

	servicemocks "anz-training/mocks/service"
	"anz-training/service"
)

func TestCloudRunDeployer_PrepareOrder(t *testing.T) {
	b := servicemocks.NewMockGCPBinder(t)
	ensure := b.EXPECT().EnsureBase(mock.Anything).Return(nil).Once()
	b.EXPECT().BindRepo(mock.Anything, "acme", "my-app-1a2b").Return(testutil.GCPCreds, nil).Once().NotBefore(ensure)
	d := service.NewCloudRunDeployer(b, servicemocks.NewMockWorkflowDispatcher(t))
	got, err := d.Prepare(context.Background(), service.DeployTarget{ProjectID: "p1", ServiceName: "my-app-1a2b", RepoOwner: "acme", RepoName: "my-app-1a2b"})
	if err != nil || got != testutil.GCPCreds {
		t.Fatalf("creds = %+v, %v", got, err)
	}
}

func TestCloudRunDeployer_PrepareStopsWhenEnsureBaseFails(t *testing.T) {
	b := servicemocks.NewMockGCPBinder(t)
	b.EXPECT().EnsureBase(mock.Anything).Return(errors.New("boom")).Once() // BindRepo has no expectation: calling it fails the test
	d := service.NewCloudRunDeployer(b, servicemocks.NewMockWorkflowDispatcher(t))
	if _, err := d.Prepare(context.Background(), service.DeployTarget{RepoOwner: "acme", RepoName: "x"}); err == nil {
		t.Fatal("EnsureBase error must fail Prepare")
	}
}

func TestCloudRunDeployer_Trigger(t *testing.T) {
	disp := servicemocks.NewMockWorkflowDispatcher(t)
	disp.EXPECT().DispatchWorkflow(mock.Anything, ghCreds, "https://github.com/acme/repo", "deploy.yml", "main").Return(nil).Once()
	d := service.NewCloudRunDeployer(servicemocks.NewMockGCPBinder(t), disp)
	if err := d.Trigger(context.Background(), ghCreds, "https://github.com/acme/repo"); err != nil {
		t.Fatal(err)
	}
}
