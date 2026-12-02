package workerclient

import (
	"context"
	"encoding/json"
	"errors"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
)

type Worker interface {
	Generate(context.Context, v1.Request) (v1.Reply, error)
	Progress(context.Context, v1.ProgressRequest) (v1.ProgressReply, error)
	Paste(context.Context, v1.Paste) (v1.Link, error)
}
type Client struct{ *unixhttp.Client }

func New(path string) *Client { return &Client{unixhttp.New(path)} }
func (c *Client) Generate(ctx context.Context, q v1.Request) (r v1.Reply, err error) {
	path := "/v1/requests"
	if q.ModelDefault != nil {
		path = "/v1/model-requests"
	}
	err = c.Post(ctx, path, q, &r)
	if err == nil && r.ID != q.ID {
		err = errors.New("worker response ID mismatch")
	}
	return
}
func (c *Client) Progress(ctx context.Context, q v1.ProgressRequest) (r v1.ProgressReply, err error) {
	err = c.Post(ctx, "/v1/progress", q, &r)
	if err == nil && r.ID != q.ID {
		err = errors.New("worker progress ID mismatch")
	}
	return
}
func (c *Client) Paste(ctx context.Context, q v1.Paste) (r v1.Link, err error) {
	err = c.Post(ctx, "/v1/pastes", q, &r)
	if err == nil && (r.ID != q.ID || !v1.ViewerURL(r.URL)) {
		err = errors.New("invalid paste response")
	}
	return
}

func (c *Client) RunGame(ctx context.Context, job v1.GameJob, report func(v1.GameUpdate) error) error {
	path := v1.GameRequestPath + "?" + v1.GameActivityQuery + "=1"
	return c.Stream(ctx, path, job, func(d *json.Decoder) error {
		for range 24 + v1.MaxGameActivities {
			var update v1.GameUpdate
			if err := d.Decode(&update); err != nil {
				return err
			}
			if update.ID != job.ID {
				return errors.New("worker game ID mismatch")
			}
			if err := report(update); err != nil {
				return err
			}
			if update.Stage == "done" || update.Stage == "failed" || update.Stage == "busy" || update.Stage == "unavailable" {
				return nil
			}
		}
		return errors.New("worker game event limit")
	})
}

func (c *Client) GameReceipt(ctx context.Context, id string) (r v1.GameUpdate, err error) {
	err = c.Post(ctx, v1.GameReceiptPath, v1.GameJob{ID: id}, &r)
	if err == nil && (r.ID != id || r.Stage != "missing" && !r.Published()) {
		err = errors.New("invalid worker game receipt")
	}
	return
}
