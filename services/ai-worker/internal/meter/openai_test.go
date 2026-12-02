package meter

import (
	"context"
	"encoding/json"
	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	v1 "lolo.local/contracts/v1"
	"testing"
)

func TestProviderSearchCount(t *testing.T) {
	var r responses.Response
	err := json.Unmarshal([]byte(`{"model":"gpt-6.2-sol","tool_usage":{"web_search":{"num_requests":2}},"usage":{"input_tokens":100,"output_tokens":8,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":50,"cache_write_tokens_details":{"ttl_12h_tokens":15,"ttl_30m_tokens":35}},"output_tokens_details":{"reasoning_tokens":7}},"output":[{"type":"web_search_call","action":{"type":"open_page"}}]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	e := responseEvent(&r, "fallback", true)
	m := e.Tokens[0]
	if e.Searches != 2 || e.Incomplete || m.Partial || m.Write12h != 15 || m.Write30m != 35 || m.Reasoning != 7 {
		t.Fatal(e)
	}
	r.ToolUsage = responses.ResponseToolUsage{}
	if !responseEvent(&r, "fallback", true).Incomplete {
		t.Fatal("absent billable search counts must stay unknown")
	}
}

type receipts []v1.MeterEvent

func (r *receipts) Post(ctx context.Context, path string, in, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	*out.(*bool) = true
	*r = append(*r, in.(v1.MeterEvent))
	return nil
}
func TestImageAndSVGSettlementAfterCancel(t *testing.T) {
	var received receipts
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = Bind(ctx, "req", true, &received)
	_, err := Image(ctx, "gpt-image-2.6-flare", "svg", "openai.image_generate", func() (*sdk.ImagesResponse, error) {
		cancel()
		var r sdk.ImagesResponse
		err := json.Unmarshal([]byte(`{"usage":{"input_tokens":60,"input_tokens_details":{"text_tokens":20,"image_tokens":40},"output_tokens":200},"svg_usage":{"model":"gpt-6.2-sol","input_tokens":30,"output_tokens":400,"reasoning_tokens":80}}`), &r)
		return &r, err
	})
	if err != nil || len(received) != 2 {
		t.Fatal(received, err)
	}
	last := received[1]
	if last.ID != received[0].ID || len(last.Tokens) != 2 || last.Tokens[0].Partial || last.Tokens[1].Partial || last.Tokens[1].Reasoning != 80 || last.Tokens[0].ImageInput != 40 {
		t.Fatal(last)
	}
}
