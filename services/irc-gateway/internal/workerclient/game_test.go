package workerclient

import (
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	v1 "lolo.local/contracts/v1"
)

func TestRunGameReadsPastFormerStreamLimits(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "w")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	job := v1.GameJob{ID: "ABCDEFGHIJKLMNOPQRST", Brief: "Arcade"}
	const rounds = 1800 // Cross both the previous event count and total byte limit.
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enc := json.NewEncoder(w)
		for range rounds {
			for _, stage := range []string{"building", "testing"} {
				if err := enc.Encode(v1.GameUpdate{ID: job.ID, Stage: stage}); err != nil {
					return
				}
			}
		}
		_ = enc.Encode(v1.GameUpdate{ID: job.ID, Stage: "done"})
	})}
	go server.Serve(listener)
	defer server.Close()
	var stages int
	err = New(sock).RunGame(t.Context(), job, func(u v1.GameUpdate) error {
		stages++
		if stages == rounds*2+1 && u.Stage != "done" {
			t.Fatal("missing terminal stage")
		}
		return nil
	})
	if err != nil || stages != rounds*2+1 {
		t.Fatalf("stages=%d error=%v", stages, err)
	}
}

func TestRunGameRejectsOversizedRecord(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "w")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	job := v1.GameJob{ID: "ABCDEFGHIJKLMNOPQRST"}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(v1.GameUpdate{ID: job.ID, Stage: "done", Reason: strings.Repeat("x", 128<<10)})
	})}
	go server.Serve(listener)
	defer server.Close()
	if err := New(sock).RunGame(t.Context(), job, func(v1.GameUpdate) error {
		t.Fatal("accepted oversized record")
		return nil
	}); err == nil {
		t.Fatal("expected a stream error")
	}
}
