package transcript

import (
	"context"
	"testing"
)

func TestTimestampedWindow(t *testing.T) {
	r, e := Read(context.Background(), "WEBVTT\n\n00:00:01.000 --> 00:00:04.500\nHello &amp; bye\n\n2\n00:00:05,500 --> 00:00:09,000\nSecond cue\n", "", true)
	if e != nil {
		t.Fatal(e)
	}
	w, e := Window(r, "4", "6", "second", "")
	if e != nil || len(w.Cues) != 1 || w.Cues[0].Start != 5.5 {
		t.Fatal(w, e)
	}
}
