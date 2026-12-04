package toolspec

var Song = Definition{
	Name: "create_song", Minimum: Normal, Mutation: true,
	Description: "Create a song on Suno or make a new version of a track from a reference. Call only when asked to create music. Explain the inputs and results when asked how the tool works. One generation uses the connected account's credits and can return multiple takes. When retry_available is true, one revised original generation is available within this request. Use a fresh original brief for the requested song, with original lyrics or a newly described musical direction that changes the rejected material. Preserve the speaker's genre, theme, vocal format and any required lyrics. Describe the music in terms of instrumentation and rhythm and omit artist imitations and borrowed lyrics. An all-takes-failed result alone gives no cause. Other music formats require the speaker's agreement. Lolo selects the newest eligible Suno flagship, or Suno's required MIDI model for a score. Choose creative controls that fit the request and preserve explicit settings. A reference can be a finished Suno song the account may remix, a direct public HTTPS link shared by the verified speaker now or earlier to their own MIDI, MP3 or WAV, or a raw Botbin music-file link returned by the owner's successful Bash command this turn. File inputs are uploaded to the connected Suno account. A request that requires a source authorizes generation only from that source. Report a source failure if it cannot be used. Finished takes are shared as public Botbin MP3s when available, with Suno links as fallback.",
	Fields: map[string]string{
		"title":           "Song title, or empty to let Suno choose.",
		"style":           "For a new song, describe genre, arrangement, mood and vocal direction. Empty when using a reference.",
		"lyrics":          "Custom lyrics for a new sung song. Empty for an instrumental or a reference.",
		"vocals":          "For a new song, choose sung or instrumental. For a reference, describe the vocal direction in description and leave this empty.",
		"seconds":         "Target length in seconds (15–360) for a new song, or empty for Suno's default. Leave empty for a reference.",
		"source_url":      "An observed https://suno.com/song/ link, a direct public HTTPS link to the speaker's own .mid/.midi (up to 256 KiB) or MP3/WAV (up to 8 MiB), or a raw Botbin music-file link from a successful owner Bash command this turn. Empty for a song with no source.",
		"description":     "For a reference, say what Suno should preserve or change. Describe the musical direction, a cover, an extension or a section edit. Refer to the source by title if known and put its link only in source_url. Empty for a new song.",
		"weirdness":       "0–100, from conventional to experimental, or empty for Suno's default.",
		"style_influence": "0–100, from loose to close adherence to the style, or empty for Suno's default.",
		"variety":         "Whole number 0–4, from no reinterpretation of style to maximum reinterpretation, or empty for Suno's default.",
		"exclude":         "For a new song, styles, sounds or instruments to avoid, or empty. For a reference, describe exclusions in description.",
		"vocal_gender":    "Optional male or female vocal setting for a new sung song, or empty to let Suno choose. For a reference, describe it in description.",
		"max_mode":        "Use yes only when the speaker explicitly asks for Suno Max Mode on a new song. Max Mode costs more credits. Otherwise leave empty.",
	}, AllowEmpty: []string{"title", "style", "lyrics", "vocals", "seconds", "source_url", "description", "weirdness", "style_influence", "variety", "exclude", "vocal_gender", "max_mode"},
	Choices: map[string][]string{"vocals": {"", "sung", "instrumental"}, "vocal_gender": {"", "male", "female"}, "max_mode": {"", "yes"}},
}
