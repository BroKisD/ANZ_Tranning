package service

import (
	"testing"

	"cloud.google.com/go/run/apiv2/runpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var _ JobRunner = (*CloudRunJobs)(nil)

func TestExecutionState(t *testing.T) {
	cond := func(s runpb.Condition_State) []*runpb.Condition {
		return []*runpb.Condition{
			{Type: "Started", State: runpb.Condition_CONDITION_SUCCEEDED},
			{Type: "Completed", State: s},
		}
	}
	tests := []struct {
		name string
		e    *runpb.Execution
		want JobState
	}{
		{"nil", nil, JobRunning},
		{"no conditions", &runpb.Execution{}, JobRunning},
		{"running", &runpb.Execution{RunningCount: 1, Conditions: cond(runpb.Condition_CONDITION_RECONCILING)}, JobRunning},
		{"pending", &runpb.Execution{Conditions: cond(runpb.Condition_CONDITION_PENDING)}, JobRunning},
		{"succeeded", &runpb.Execution{SucceededCount: 1, CompletionTime: timestamppb.Now(), Conditions: cond(runpb.Condition_CONDITION_SUCCEEDED)}, JobSucceeded},
		{"failed", &runpb.Execution{FailedCount: 1, CompletionTime: timestamppb.Now(), Conditions: cond(runpb.Condition_CONDITION_FAILED)}, JobFailed},
		{"cancelled", &runpb.Execution{CancelledCount: 1, CompletionTime: timestamppb.Now(), Conditions: cond(runpb.Condition_CONDITION_FAILED)}, JobCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := executionState(tt.e); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
