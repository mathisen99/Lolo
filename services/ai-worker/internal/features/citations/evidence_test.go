package citations

import (
	"slices"
	"strings"
	"testing"

	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/websearch"
	v1 "lolo.local/contracts/v1"
)

func TestSelectOnlyConsultedSources(t *testing.T) {
	a, b := "https://example.org/post#reply", "https://example.org/paper?id=2"
	lead := "https://example.org/unopened"
	evidence := Set{}
	for _, result := range []v1.ToolResult{
		{Status: "ok", Data: websearch.Findings{Citations: []websearch.Source{{URL: a}}, Candidates: []websearch.Source{{URL: lead}}}},
		{Status: "ok", Data: browserbase.Page{URL: lead}},
		{Status: "access_denied", Data: browserbase.Page{URL: lead, Text: "denied"}},
		{Status: "output_limit", SourceURLs: []string{b, "file:///private"}},
	} {
		for _, link := range URLs(result) {
			evidence[link] = true
		}
	}
	links, rejected := evidence.Select([]string{b, lead, b}, []string{a, lead})
	if !slices.Equal(rejected, []string{lead}) || !slices.Equal(links, []string{b, a}) || len(evidence) != 2 {
		t.Fatal(evidence, links, rejected)
	}
	if value := Include("See "+a, links, []string{a}); value != "See "+a+" "+b {
		t.Fatal(value)
	}
}

func TestOmitUnlinksOnlyRejectedCitations(t *testing.T) {
	const bad = "https://example.org/paper"
	const good = "https://example.org/paper#results"
	const output = "https://botbin.net/paste/Ab12Cd34Ef56"
	in := "[Finding](" + bad + ") (" + bad + "), <" + bad + "> or `" + bad + "`. " + good + " " + output
	if got := Omit(in, []string{bad}); strings.Contains(got, "("+bad+")") ||
		strings.Contains(got, "<"+bad+">") || strings.Contains(got, "`"+bad+"`") ||
		!strings.Contains(got, "Finding") || !strings.Contains(got, good) || !strings.Contains(got, output) {
		t.Fatal(got)
	}
}

func TestPasteEvidenceAndRevision(t *testing.T) {
	const read = "https://botbin.net/paste/AbcDeF123456"
	const other = "https://botbin.net/paste/AbcDef123456"
	sources := Set{read: true}
	for _, text := range []string{read, read + ";", read + "/", "**" + read + "**", "[source](" + read + ")"} {
		if sources.UnverifiedPaste(text, nil) {
			t.Error("unexpected revision for", text)
		}
	}
	if !sources.UnverifiedPaste("[source]("+other+")", nil) || sources.UnverifiedPaste(other, []string{other}) ||
		(Set{"https://example.org/": true}).UnverifiedPaste(other, nil) {
		t.Fatal("expected revision only for a mismatch with paste evidence")
	}
	links, _ := sources.Select(nil, []string{read + "**", read + "/", other})
	if !slices.Equal(links, []string{read}) {
		t.Fatal(links)
	}
}
