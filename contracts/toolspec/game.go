package toolspec

import "maps"

const GameBriefLimit = 2048

var CreateGame = Definition{
	Name: "create_game", Gateway: true, Mutation: true, Minimum: OwnerOnly,
	Description: "Queue a simple, playable web game that Codex can finish in one self-contained build. Codex chooses the implementation and framework to fit the brief. If the requested scope needs a large production, explain the limit and offer a smaller playable version for the speaker to choose before queueing. The background worker tests player input in a browser and delivers an unlisted 24-hour Botbin game link in this channel. A successful call returns a task reference immediately. Include it in your reply. If the tool cannot queue the build, explain the returned result. Provide standalone source only if the speaker asks for it.",
	Fields: map[string]string{
		"brief":      "A self-contained game brief grounded in the speaker's request and relevant conversation. Include the theme, gameplay, visuals, controls, or audio the speaker wants. Preserve requested mechanics, reference details and framework preferences. Use only material fit for public sharing.",
		"soundtrack": "Use scrimshaw for the standard build (audio is optional), or suno when the speaker requests a Suno soundtrack.",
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
