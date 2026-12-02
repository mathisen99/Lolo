package botbin

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

type countingUpload struct {
	calls atomic.Int32
	err   error
}

func (c *countingUpload) Upload(context.Context, string) (string, error) {
	c.calls.Add(1)
	return "https://botbin.net/test", c.err
}
func TestPublicationOncePerAnswer(t *testing.T) {
	for _, failure := range []error{nil, errors.New("uncertain upload")} {
		client := &countingUpload{err: failure}
		o := NewOnce(client)
		done := make(chan error, 2)
		for _, body := range []string{"requested content", "formatted overflow"} {
			go func() { _, err := o.Publish(context.Background(), "first", body); done <- err }()
		}
		for range 2 {
			if <-done != failure {
				t.Fatal("inconsistent retry outcome")
			}
		}
		if client.calls.Load() != 1 {
			t.Fatal("duplicate paste")
		}
		o.Publish(context.Background(), "second", "another answer")
		if client.calls.Load() != 2 {
			t.Fatal("paste limit crossed answer boundary")
		}
	}
}
