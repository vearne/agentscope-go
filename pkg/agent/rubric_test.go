package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
)

func graderJSONResponse(result GraderVerdict, explanation string, criteria []CriterionEval) string {
	resp := GraderResponse{
		Result:      result,
		Explanation: explanation,
		Criteria:    criteria,
	}
	b, _ := json.Marshal(resp)
	return string(b)
}

func TestNewRubricMiddleware_Validation(t *testing.T) {
	_, err := NewRubricMiddleware()
	if err == nil {
		t.Fatal("expected error when model is missing")
	}

	mockM := &mockModel{}
	_, err = NewRubricMiddleware(WithRubricModel(mockM), WithRubricMaxIterations(0))
	if err == nil {
		t.Fatal("expected error for max_iterations=0")
	}

	_, err = NewRubricMiddleware(WithRubricModel(mockM), WithRubricMaxIterations(21))
	if err == nil {
		t.Fatal("expected error for max_iterations=21")
	}
}

func TestParseGraderResponse(t *testing.T) {
	raw := graderJSONResponse(GraderSatisfied, "all good", []CriterionEval{
		{Name: "has three lines", Passed: true},
	})
	resp, err := parseGraderResponse(raw)
	if err != nil {
		t.Fatalf("parseGraderResponse: %v", err)
	}
	if resp.Result != GraderSatisfied {
		t.Errorf("expected satisfied, got %s", resp.Result)
	}
}

func TestGraderResponse_ValidateInconsistent(t *testing.T) {
	resp := GraderResponse{
		Result:      GraderSatisfied,
		Explanation: "ok",
		Criteria:    []CriterionEval{{Name: "x", Passed: false, Gap: "missing"}},
	}
	if err := resp.validate(); err == nil {
		t.Fatal("expected validation error for inconsistent satisfied+fail")
	}
}

func TestBuildGraderTranscript_SkipsGraderMessagesForOriginalPrompt(t *testing.T) {
	revision := newRubricRevisionMsg("assistant", RubricEvaluation{
		Explanation: "fix it",
		Criteria:    []CriterionEval{{Name: "tone", Passed: false, Gap: "too formal"}},
	})
	msgs := []*message.Msg{
		NewUserMsg("user", "original prompt"),
		message.NewMsg("assistant", "first draft", "assistant"),
		revision,
		message.NewMsg("assistant", "revised draft", "assistant"),
	}
	transcript := buildGraderTranscript(msgs)
	if !containsAll(transcript, "original prompt", "first draft", "revised draft") {
		t.Errorf("transcript missing expected content: %s", transcript)
	}
	// Revision messages appear in the tail (grader sees prior feedback), but the
	// original user prompt must still be the first human message, not the revision.
	firstHumanIdx := indexOf(transcript, "original prompt")
	revisionIdx := indexOf(transcript, "fix it")
	if firstHumanIdx < 0 || revisionIdx < 0 {
		t.Fatalf("expected both original prompt and revision in transcript: %s", transcript)
	}
	if firstHumanIdx > revisionIdx {
		t.Error("original user prompt should appear before grader revision in transcript")
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !contains(s, p) {
			return false
		}
	}
	return true
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestDeepAgent_RubricSatisfied(t *testing.T) {
	agentModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("spring haiku here")}),
		},
	}
	graderModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderSatisfied, "meets rubric", []CriterionEval{
					{Name: "theme is spring", Passed: true},
				})),
			}),
		},
	}
	rubric, err := NewRubricMiddleware(
		WithRubricModel(graderModel),
		WithRubricFormatter(&mockFormatter{}),
	)
	if err != nil {
		t.Fatalf("NewRubricMiddleware: %v", err)
	}

	ag := NewDeepAgent(
		WithDeepModel(agentModel),
		WithDeepFormatter(&mockFormatter{}),
		WithDeepCompressor(&TruncatingCompressor{}),
		WithDeepRubric(rubric),
	)

	msg := NewUserMsgWithRubric("user", "Write a haiku about spring.", "- theme is spring")
	resp, err := ag.Reply(context.Background(), msg)
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if resp.GetTextContent() != "spring haiku here" {
		t.Errorf("unexpected response: %s", resp.GetTextContent())
	}
	if ag.RubricState().Status == nil || *ag.RubricState().Status != RubricSatisfied {
		t.Errorf("expected rubric status satisfied, got %v", ag.RubricState().Status)
	}
	if len(ag.RubricState().Evaluations) != 1 {
		t.Errorf("expected 1 evaluation, got %d", len(ag.RubricState().Evaluations))
	}
}

func TestDeepAgent_RubricNeedsRevisionThenSatisfied(t *testing.T) {
	agentModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("draft v1")}),
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("draft v2")}),
		},
	}
	graderModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderNeedsRevision, "missing detail", []CriterionEval{
					{Name: "mentions light", Passed: false, Gap: "add light"},
				})),
			}),
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderSatisfied, "good now", []CriterionEval{
					{Name: "mentions light", Passed: true},
				})),
			}),
		},
	}
	rubric, err := NewRubricMiddleware(
		WithRubricModel(graderModel),
		WithRubricFormatter(&mockFormatter{}),
		WithRubricMaxIterations(3),
	)
	if err != nil {
		t.Fatalf("NewRubricMiddleware: %v", err)
	}

	ag := NewDeepAgent(
		WithDeepModel(agentModel),
		WithDeepFormatter(&mockFormatter{}),
		WithDeepCompressor(&TruncatingCompressor{}),
		WithDeepRubric(rubric),
	)

	msg := NewUserMsgWithRubric("user", "Summarize photosynthesis.", "- mentions light")
	resp, err := ag.Reply(context.Background(), msg)
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if resp.GetTextContent() != "draft v2" {
		t.Errorf("expected revised draft, got %s", resp.GetTextContent())
	}
	if ag.RubricState().Status == nil || *ag.RubricState().Status != RubricSatisfied {
		t.Errorf("expected satisfied, got %v", ag.RubricState().Status)
	}
	if len(ag.RubricState().Evaluations) != 2 {
		t.Errorf("expected 2 evaluations, got %d", len(ag.RubricState().Evaluations))
	}
}

func TestDeepAgent_RubricMaxIterationsReached(t *testing.T) {
	agentModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("draft v1")}),
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("draft v2")}),
		},
	}
	graderModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderNeedsRevision, "still bad", []CriterionEval{
					{Name: "complete", Passed: false, Gap: "incomplete"},
				})),
			}),
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderNeedsRevision, "still bad", []CriterionEval{
					{Name: "complete", Passed: false, Gap: "incomplete"},
				})),
			}),
		},
	}
	rubric, err := NewRubricMiddleware(
		WithRubricModel(graderModel),
		WithRubricFormatter(&mockFormatter{}),
		WithRubricMaxIterations(2),
	)
	if err != nil {
		t.Fatalf("NewRubricMiddleware: %v", err)
	}

	ag := NewDeepAgent(
		WithDeepModel(agentModel),
		WithDeepFormatter(&mockFormatter{}),
		WithDeepCompressor(&TruncatingCompressor{}),
		WithDeepRubric(rubric),
	)

	msg := NewUserMsgWithRubric("user", "task", "- complete")
	resp, err := ag.Reply(context.Background(), msg)
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if resp.GetTextContent() != "draft v2" {
		t.Errorf("expected last draft, got %s", resp.GetTextContent())
	}
	if ag.RubricState().Status == nil || *ag.RubricState().Status != RubricMaxIterationsReached {
		t.Errorf("expected max_iterations_reached, got %v", ag.RubricState().Status)
	}
}

func TestDeepAgent_RubricNoOpWithoutRubricOnMsg(t *testing.T) {
	graderModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{
				message.NewTextBlock(graderJSONResponse(GraderSatisfied, "ok", nil)),
			}),
		},
	}
	rubric, err := NewRubricMiddleware(
		WithRubricModel(graderModel),
		WithRubricFormatter(&mockFormatter{}),
	)
	if err != nil {
		t.Fatalf("NewRubricMiddleware: %v", err)
	}

	agentModel := &mockModel{
		responses: []*model.ChatResponse{
			model.NewChatResponse([]message.ContentBlock{message.NewTextBlock("hello")}),
		},
	}
	ag := NewDeepAgent(
		WithDeepModel(agentModel),
		WithDeepFormatter(&mockFormatter{}),
		WithDeepCompressor(&TruncatingCompressor{}),
		WithDeepRubric(rubric),
	)

	resp, err := ag.Reply(context.Background(), NewUserMsg("user", "hi"))
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if resp.GetTextContent() != "hello" {
		t.Errorf("unexpected response: %s", resp.GetTextContent())
	}
	if graderModel.callCount != 0 {
		t.Errorf("grader should not run without rubric on message, calls=%d", graderModel.callCount)
	}
}
