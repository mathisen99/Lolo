package meter

import (
	"context"
	"errors"
	"github.com/openai/openai-go/v3/shared"
	"lolo.local/contracts/modelpolicy"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	v1 "lolo.local/contracts/v1"
)

func failed(err error) v1.MeterEvent {
	status := "unknown"
	var api *sdk.Error
	if errors.As(err, &api) {
		switch api.StatusCode {
		case 401, 403, 404, 429:
			status = "rejected"
		case 400, 422:
			switch api.Code {
			case "missing_required_parameter", "invalid_value", "unknown_parameter", "unsupported_parameter", "context_length_exceeded":
				status = "rejected"
			}
		}
	}
	return v1.MeterEvent{Status: status}
}

func Response(ctx context.Context, client sdk.Client, kind string, p responses.ResponseNewParams) (*responses.Response, error) {
	x := execInfo(ctx)
	if x.agent != "" && p.Model == x.profile.Model && kind != "openai.action_check" {
		p.Reasoning.Effort = shared.ReasoningEffort(x.profile.Effort)
	}
	pctx := context.WithValue(ctx, callKey{}, modelpolicy.Profile{Model: p.Model, Effort: string(p.Reasoning.Effort)})
	release, err := slot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	var reserved int64
	if x.budget != nil {
		var ok bool
		keep := int64(1024)
		if x.agent != "main" {
			keep = 512
		}
		if kind == "openai.chat" {
			keep = 0
		}
		reserved, ok = x.budget.reserve(p.MaxOutputTokens.Value, keep)
		if !ok {
			return nil, ErrBudget
		}
		p.MaxOutputTokens = sdk.Int(reserved)
	}
	finish, err := Begin(pctx, kind)
	if err != nil {
		if x.budget != nil {
			x.budget.refund(reserved)
		}
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		finish(v1.MeterEvent{Status: "rejected"})
		if x.budget != nil {
			x.budget.refund(reserved)
		}
		return nil, err
	}
	search := kind == "openai.web_search"
	var allowance *searchAllowance
	if search {
		allowance, _ = ctx.Value(searchAllowanceKey{}).(*searchAllowance)
		p.MaxToolCalls = sdk.Int(1)
		if allowance != nil {
			allowance.spent = allowance.extra
			p.MaxToolCalls = sdk.Int(int64(1 + allowance.extra))
		}
	}
	r, err := client.Responses.New(ctx, p)
	if err != nil {
		f := failed(err)
		if allowance != nil && f.Status == "rejected" {
			allowance.spent = 0
		}
		finish(f)
		if x.budget != nil && f.Status == "rejected" {
			x.budget.refund(reserved)
		}
		return nil, err
	}
	if x.budget != nil {
		x.budget.refund(reserved - r.Usage.OutputTokens)
	}
	if allowance != nil {
		allowance.settle(r)
	}
	finish(responseEvent(r, p.Model, search))
	return r, nil
}

// ResponseTokens preserves measured cache tiers and missing usage fields.
func ResponseTokens(r *responses.Response, model string) v1.TokenMeter {
	u := r.Usage
	d := u.InputTokensDetails
	if r.Model != "" {
		model = r.Model
	}
	t := v1.TokenMeter{Model: model, Tier: string(r.ServiceTier), Input: u.InputTokens, Output: u.OutputTokens, Cached: d.CachedTokens, Write30m: d.CacheWriteTokens, Reasoning: u.OutputTokensDetails.ReasoningTokens}
	if d.JSON.CacheWriteTokensDetails.Valid() {
		split := d.CacheWriteTokensDetails
		t.Write30m = split.Ttl30mTokens
		t.Write12h = split.Ttl12hTokens
		t.Partial = t.Write30m+t.Write12h != d.CacheWriteTokens
	}
	t.Partial = t.Partial || !u.JSON.InputTokens.Valid() || !u.JSON.OutputTokens.Valid() || (u.InputTokens > 0 && (!d.JSON.CacheWriteTokens.Valid() || !d.JSON.CachedTokens.Valid()))
	return t
}

func responseEvent(r *responses.Response, model string, search bool) v1.MeterEvent {
	e := v1.MeterEvent{Status: "measured", Tokens: []v1.TokenMeter{ResponseTokens(r, model)}}
	if search {
		w := r.ToolUsage.WebSearch
		if w.JSON.NumRequests.Valid() {
			e.Searches = w.NumRequests
		} else {
			e.Incomplete = true
		}
	}
	return e
}

func Image(ctx context.Context, model, format, kind string, call func() (*sdk.ImagesResponse, error)) (*sdk.ImagesResponse, error) {
	finish, err := Begin(ctx, kind)
	if err != nil {
		return nil, err
	}
	r, err := call()
	if err != nil {
		finish(failed(err))
		return nil, err
	}
	u := r.Usage
	d := u.InputTokensDetails
	t := v1.TokenMeter{Model: model, Image: true, Input: u.InputTokens, Output: u.OutputTokens, TextInput: d.TextTokens, ImageInput: d.ImageTokens}
	t.Partial = !u.JSON.InputTokens.Valid() || !u.JSON.OutputTokens.Valid() || d.TextTokens+d.ImageTokens != t.Input || u.OutputTokensDetails.TextTokens != 0
	e := v1.MeterEvent{Status: "measured", Units: int64(len(r.Data)), Tokens: []v1.TokenMeter{t}}
	if r.JSON.SvgUsage.Valid() {
		a := r.SvgUsage
		e.Tokens = append(e.Tokens, v1.TokenMeter{Model: a.Model, Input: a.InputTokens, Output: a.OutputTokens, Reasoning: a.ReasoningTokens, Partial: !a.JSON.InputTokens.Valid() || !a.JSON.OutputTokens.Valid()})
	} else if format == "svg" {
		e.Incomplete = true
	}
	finish(e)
	return r, nil
}
