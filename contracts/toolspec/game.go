package toolspec

import "maps"

const GameBriefLimit = 2048

var CreateGame = Definition{
	Name: "create_game", Gateway: true, Mutation: true, Minimum: OwnerOnly,
	Description: "Queue an original, playable single-player 2D browser game the speaker asks you to make. The background Codex build handles implementation, audio, browser testing, and delivery as an unlisted 24-hour Botbin game link in this channel. Returning that link is part of delivering the playable game. A game reference can describe a genre or style for the original design. A successful call returns a task reference immediately. Include it in your reply. If the tool cannot queue the build, explain the returned result. Provide standalone source only if the speaker asks for it.",
	Fields: map[string]string{
		"brief":      "A self-contained game brief grounded in the speaker's request and relevant conversation. Include the theme, gameplay, visuals, controls, or audio the speaker wants. Keep names, rules, and assets original. Use only material fit for public sharing.",
		"soundtrack": "scrimshaw for browser-synth music by default, or suno when the speaker requests Suno.",
	},
	Choices: map[string][]string{"soundtrack": {"scrimshaw", "suno"}},
}

var GameWithImages = func() Definition {
	d := CreateGame
	d.Fields = maps.Clone(d.Fields)
	d.Fields["images"] = "Observed public PNG, JPEG or GIF URLs or request file handles, in order, separated by spaces. Up to four with a combined 2 MiB limit. Leave empty for generated artwork. Refer to them as image1, image2 and so on in the brief, explaining their intended uses."
	return d
}()

var GameTask = Definition{
	Name: "read_game_task", Gateway: true, Minimum: OwnerOnly,
	Description: "Read a queued or completed browser-game build belonging to the speaker in this channel. Returns its task number, current stage, and available publication or failure details. Use the referenced number or look up the latest task if the speaker asks about their game without specifying a number.",
	Fields:      map[string]string{"number": "Positive game task number, or empty for the latest game task in this channel."},
	AllowEmpty:  []string{"number"},
}
