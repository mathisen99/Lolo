// Package newsembed embeds bounded public news texts using one fixed vector space.
package newsembed

import (
	"context"
	"errors"
	sdk "github.com/openai/openai-go/v3"
	v1 "lolo.local/contracts/v1"
)

type Client struct{ API sdk.Client }

func (c Client) Embed(ctx context.Context, q v1.NewsEmbedRequest) v1.NewsEmbeddings {
	out := v1.NewsEmbeddings{Space: v1.NewsSpace, Status: "rejected"}
	if q.Reserve() == 0 {
		return out
	}
	p := sdk.EmbeddingNewParams{Model: v1.NewsModel, Dimensions: sdk.Int(v1.NewsDimensions), EncodingFormat: sdk.EmbeddingNewParamsEncodingFormatFloat, Input: sdk.EmbeddingNewParamsInputUnion{OfArrayOfStrings: q.Texts}}
	r, err := c.API.Embeddings.New(ctx, p)
	if err != nil {
		out.Status = "unknown"
		var e *sdk.Error
		if errors.As(err, &e) && e.StatusCode >= 400 && e.StatusCode < 500 && e.StatusCode != 408 {
			out.Status = "rejected"
		}
		return out
	}
	out.Status = "invalid_response"
	if r == nil || r.Model != v1.NewsModel {
		return out
	}
	if r.Usage.JSON.PromptTokens.Valid() && r.Usage.PromptTokens > 0 {
		out.Input = r.Usage.PromptTokens
	}
	if out.Input == 0 || len(r.Data) != len(q.Texts) {
		return out
	}
	vectors := make([][]byte, len(r.Data))
	for _, d := range r.Data {
		if !d.JSON.Index.Valid() || d.Index < 0 || d.Index >= int64(len(vectors)) || vectors[d.Index] != nil {
			return out
		}
		vectors[d.Index] = v1.PackNewsVector(d.Embedding)
		if vectors[d.Index] == nil {
			return out
		}
	}
	out.Status = "ok"
	out.Vectors = vectors
	return out
}
