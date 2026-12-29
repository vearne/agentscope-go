package agent

import (
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/vearne/agentscope-go/pkg/message"
	"github.com/vearne/agentscope-go/pkg/model"
	"github.com/vearne/agentscope-go/pkg/tool"
)

const (
	// StructuredOutputToolName is the tool the model calls to deliver structured output.
	StructuredOutputToolName = "generate_response"
	// StructuredOutputMetadataKey holds the structured output (map form) in the reply metadata.
	StructuredOutputMetadataKey = "structured_output"
)

const structuredOutputHint = "<system-reminder>You MUST now call the `" + StructuredOutputToolName +
	"` tool to provide your final answer in the required structured format.</system-reminder>"

type structuredState struct {
	toolName string
	schema   model.ToolSchema
	required []string
	typ      reflect.Type

	force bool
	done  bool
	value reflect.Value
	raw   map[string]interface{}
}

// newStructuredState builds the state for a pointer-to-struct target.
func newStructuredState(out interface{}) (*structuredState, error) {
	rv := reflect.ValueOf(out)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil, fmt.Errorf("structured output target must be a non-nil pointer, got %T", out)
	}
	typ := rv.Elem().Type()
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("structured output target must point to a struct, got %T", out)
	}
	params := tool.SchemaFor(typ)
	var required []string
	if req, ok := params["required"].([]string); ok {
		required = req
	}
	return &structuredState{
		toolName: StructuredOutputToolName,
		schema: model.ToolSchema{
			Type: "function",
			Function: model.FuncSchema{
				Name:        StructuredOutputToolName,
				Description: "Generate the final response in the required structured format. Call this tool once you are ready to give the final answer.",
				Parameters:  params,
			},
		},
		required: required,
		typ:      typ,
	}, nil
}

func (s *structuredState) hintMsg() *message.Msg {
	return message.NewMsg("user", structuredOutputHint, "user")
}

// handle validates the arguments of a generate_response call and records the
// result. Validation errors are returned to the model so it can retry.
func (s *structuredState) handle(toolID string, input interface{}) message.ContentBlock {
	args, ok := toMap(input)
	if !ok {
		return message.NewToolResultBlock(toolID,
			fmt.Sprintf("invalid arguments: %v. Call %s again with a JSON object.", input, s.toolName), true)
	}
	var missing []string
	for _, k := range s.required {
		if _, ok := args[k]; !ok {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return message.NewToolResultBlock(toolID,
			fmt.Sprintf("missing required fields %v. Call %s again with all required fields.", missing, s.toolName), true)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return message.NewToolResultBlock(toolID, fmt.Sprintf("invalid arguments: %v", err), true)
	}
	v := reflect.New(s.typ)
	if err := json.Unmarshal(raw, v.Interface()); err != nil {
		return message.NewToolResultBlock(toolID,
			fmt.Sprintf("arguments do not match the schema: %v. Call %s again with corrected arguments.", err, s.toolName), true)
	}
	s.value = v
	s.raw = args
	s.done = true
	return message.NewToolResultBlock(toolID, "Successfully generated the structured output.", false)
}

// finalMsg builds the reply carrying the structured output. Text from the last
// assistant message is kept; otherwise the JSON form is used as content.
func (s *structuredState) finalMsg(name string, last *message.Msg) *message.Msg {
	var text string
	if last != nil {
		for _, b := range last.Content {
			if message.IsTextBlock(b) {
				text += message.GetBlockText(b)
			}
		}
	}
	if text == "" {
		raw, _ := json.Marshal(s.raw)
		text = string(raw)
	}
	msg := message.NewMsg(name, text, "assistant")
	msg.Metadata = map[string]interface{}{StructuredOutputMetadataKey: s.raw}
	return msg
}
