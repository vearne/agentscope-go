package agent

import "context"

type ToolDecisionType int

const (
	ToolDecisionApprove ToolDecisionType = iota
	ToolDecisionReject
	ToolDecisionEdit
)

type ToolApprovalDecision struct {
	Type       ToolDecisionType
	Reason     string
	EditedArgs map[string]any
}

type ToolApprovalRequest struct {
	ToolName string
	ToolID   string
	Args     map[string]any
}

type ToolApprovalFunc func(ctx context.Context, req ToolApprovalRequest) (ToolApprovalDecision, error)
