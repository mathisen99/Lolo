package botbin

import (
	"context"
	v1 "lolo.local/contracts/v1"
	"sync"
	"time"
)

type upload struct {
	ready   chan struct{}
	link    string
	err     error
	expires time.Time
}

// Once shares one result between model calls and delivery, including ambiguous failures.
type Once struct {
	client interface {
		Upload(context.Context, string) (string, error)
	}
	mu       sync.Mutex
	requests map[string]*upload
}

func NewOnce(client interface {
	Upload(context.Context, string) (string, error)
}) *Once {
	return &Once{client: client, requests: map[string]*upload{}}
}
func (o *Once) Publish(ctx context.Context, id, body string) (string, error) {
	o.mu.Lock()
	now := time.Now()
	for k, r := range o.requests {
		if !r.expires.IsZero() && now.After(r.expires) {
			delete(o.requests, k)
		}
	}
	if r := o.requests[id]; r != nil {
		o.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-r.ready:
			return r.link, r.err
		}
	}
	r := &upload{ready: make(chan struct{})}
	o.requests[id] = r
	o.mu.Unlock()
	link, err := o.client.Upload(ctx, body)
	o.mu.Lock()
	r.link, r.err = link, err
	r.expires = time.Now().Add(v1.RequestTimeout)
	close(r.ready)
	o.mu.Unlock()
	return link, err
}
