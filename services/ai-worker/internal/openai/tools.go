package openai

import (
	"context"
	"encoding/json"
	"lolo.local/ai-worker/internal/features/artifacts"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/citations"
	"lolo.local/ai-worker/internal/responsetext"
	"lolo.local/contracts/ircformat"
	"slices"
	"strings"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func schemaTools(specs []toolspec.Definition) []responses.ToolUnionParam {
	var tools []responses.ToolUnionParam
	for _, spec := range specs {
		fields := map[string]any{}
		required := []string{}
		for k, description := range spec.Fields {
			fields[k] = map[string]string{"type": "string", "description": description}
			if options := spec.Choices[k]; len(options) > 0 {
				fields[k] = map[string]any{"type": "string", "description": description, "enum": options}
			}
			required = append(required, k)
		}
		slices.Sort(required)
		tools = append(tools, responses.ToolUnionParam{OfFunction: &responses.FunctionToolParam{Name: spec.Name, Description: sdk.String(spec.Description), Strict: sdk.Bool(true), Parameters: map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}}})
	}
	return tools
}

func enableTools(p *responses.ResponseNewParams) {
	p.Tools = schemaTools(toolspec.Legacy)
	p.Include = []responses.ResponseIncludable{responses.ResponseIncludableReasoningEncryptedContent}

}

func (g *Generator) toolOutputs(ctx context.Context, q v1.Request, p *responses.ResponseNewParams, resp *responses.Response, used *int, round int) bool {
	var outputs responses.ResponseInputParam
	for _, item := range resp.Output {
		if item.Type != "function_call" {
			continue
		}
		result := v1.ToolResult{Status: "tool_limit"}
		if *used < 4 {
			(*used)++
			raw := json.RawMessage(item.AsFunctionCall().Arguments)
			if !json.Valid(raw) {
				result.Status = "invalid_arguments"
			} else {
				err := g.tools.Post(ctx, "/v1/tools", v1.ToolCall{RequestID: q.ID, Name: item.Name, Arguments: raw, Round: round, RoundUsage: responseUsage(resp)}, &result)
				if err != nil {
					result = v1.ToolResult{Status: "unavailable"}
				}
			}
		}
		data, _ := json.Marshal(result)
		output := responses.ResponseInputItemParamOfFunctionCallOutput(string(data))
		output.OfFunctionCallOutput.CallID = sdk.String(item.CallID)
		outputs = append(outputs, output)
	}
	if len(outputs) == 0 {
		return false
	}
	// Store is false. Replay the returned items including the encrypted reasoning
	// and any assistant commentary before the corresponding function outputs.
	for _, item := range resp.Output {
		raw := json.RawMessage(item.RawJSON())
		p.Input.OfInputItemList = append(p.Input.OfInputItemList, param.Override[responses.ResponseInputItemUnionParam](raw))
	}
	p.Input.OfInputItemList = append(p.Input.OfInputItemList, outputs...)
	return true
}

func readAnswer(reply *v1.Reply, resp *responses.Response, sources citations.Set, files *artifacts.Set, observed ...string) {
	var answer struct {
		Answer, Summary string
		Sources         []string `json:"source_urls"`
		Show            bool     `json:"show_sources"`
	}
	if resp.Status != "completed" || json.Unmarshal([]byte(responsetext.Final(resp)), &answer) != nil || strings.TrimSpace(answer.Answer) == "" {
		reply.Failure = "incomplete_answer"
		return
	}
	answer.Answer = files.Render(ircformat.ExpandPasteLinks(answer.Answer), observed)
	answer.Summary = files.Render(ircformat.ExpandPasteLinks(answer.Summary), observed)
	printed := attachment.Links(ircformat.PlainLinks(answer.Answer))
	links, rejected := sources.Select(answer.Sources, printed)
	// A user may ask for the original shared URL without independently verifying the page.
	var references []string
	rejected = slices.DeleteFunc(rejected, func(u string) bool {
		if slices.Contains(observed, u) {
			references = append(references, u)
			return true
		}
		return false
	})
	reply.Answer = strings.TrimSpace(citations.Omit(answer.Answer, rejected))
	reply.Summary = strings.TrimSpace(citations.Omit(answer.Summary, rejected))
	if reply.Answer == "" {
		reply.Answer = reply.Summary
		if reply.Answer == "" {
			reply.Answer = strings.Join(links, " ")
		}
		if reply.Answer == "" {
			reply.Failure = "citation_unverified"
			return
		}
	}
	reply.SourceURLs = links
	if answer.Show {
		links = append(slices.Clip(links), references...)
		reply.Answer = citations.Include(reply.Answer, links, attachment.Links(ircformat.PlainLinks(reply.Answer)))
		reply.Summary = citations.Include(reply.Summary, links, attachment.Links(ircformat.PlainLinks(reply.Summary)))
	}
}
