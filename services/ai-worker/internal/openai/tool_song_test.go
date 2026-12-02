package openai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

func TestSongControlPercentages(t *testing.T) {
	args := map[string]*string{"weirdness": new(string), "style_influence": new(string), "variety": new(string)}
	*args["weirdness"] = "0"
	*args["style_influence"] = "75.5"
	*args["variety"] = "4"
	got, err := songControls(args)
	want := map[string]any{"weirdness": 0.0, "style_influence": 0.755, "variety": 4}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
	*args["weirdness"] = "NaN"
	if _, err := songControls(args); err == nil {
		t.Fatal("accepted a nonnumeric slider")
	}
}

func TestSongFileSourceRequiresTheCurrentMention(t *testing.T) {
	const source = "https://example.com/score.mid"
	args := map[string]*string{}
	for field := range toolspec.Song.Fields {
		args[field] = new(string)
	}
	*args["source_url"] = source
	*args["description"] = "Play the melody as synthwave."
	authorized := errors.New("stop before contacting Suno")
	auth := func(string, string) error { return authorized }
	g := &Generator{}
	ask := v1.Request{ID: "req"}
	if _, err := g.createSong(t.Context(), ask, args, auth); err == nil || err.Error() != "song_source_not_shared" {
		t.Fatal(err)
	}
	ask.Ask.Text = "Lolo, play my melody from " + source
	if _, err := g.createSong(t.Context(), ask, args, auth); !errors.Is(err, authorized) {
		t.Fatal(err)
	}
}

func TestSongCanUseOnlyThisOwnersConfirmedShellUpload(t *testing.T) {
	const source = "https://files.botbin.net/Ab12Cd34Ef56.mid"
	args := map[string]*string{}
	for field := range toolspec.Song.Fields {
		args[field] = new(string)
	}
	*args["source_url"] = source
	*args["description"] = "Play the uploaded melody."
	grants := toolspec.Policy{}.Grants("owner")
	q := v1.Request{ID: "request", HostShell: true, ToolAccess: &grants, Ask: v1.Line{Text: "Make a song from the MIDI you upload in Bash."}}
	stopped := errors.New("stop before contacting Suno")
	auth := func(string, string) error { return stopped }
	success := v1.ToolResult{Status: "ok", Data: map[string]any{"output": source}}
	ctx := context.WithValue(t.Context(), hostSongSourcesKey{}, make(map[string]bool))
	g := &Generator{}
	rememberHostSongSources(ctx, v1.ToolResult{Status: "command_failed", Data: success.Data})
	if _, err := g.createSong(ctx, q, args, auth); err == nil || err.Error() != "song_source_not_shared" {
		t.Fatal(err)
	}
	rememberHostSongSources(ctx, success)
	if _, err := g.createSong(ctx, q, args, auth); !errors.Is(err, stopped) {
		t.Fatal(err)
	}
	if _, err := g.createSong(t.Context(), q, args, auth); err == nil || err.Error() != "song_source_not_shared" {
		t.Fatal("source leaked outside the request", err)
	}
	q.HostShell = false
	if _, err := g.createSong(ctx, q, args, auth); err == nil || err.Error() != "song_source_not_shared" {
		t.Fatal("non-owner accepted Bash source", err)
	}
}

func TestArchivedMusicKeepsVerifiedAuthor(t *testing.T) {
	const src = "https://music.example.org/melody.mid"
	args := map[string]*string{}
	for k := range toolspec.Song.Fields {
		args[k] = new(string)
	}
	*args["source_url"] = src
	*args["description"] = "Play my melody"
	stop := errors.New("source accepted")
	q := v1.Request{Ask: v1.Line{Speaker: "NewNick", Person: "member", Text: "Play my older melody"}, History: []v1.Line{{Speaker: "OldNick", Person: "member", Text: src}}}
	g := Generator{}
	auth := func(string, string) error { return stop }
	if _, err := g.createSong(t.Context(), q, args, auth); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	q.History[0].Person = "unrelated"
	q.History[0].Speaker = q.Ask.Speaker
	if _, err := g.createSong(t.Context(), q, args, auth); err == nil || err.Error() != "song_source_not_shared" {
		t.Fatal(err)
	}
}
