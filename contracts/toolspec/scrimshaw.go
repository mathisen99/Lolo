package toolspec

var Scrimshaw = Definition{
	Name: "create_scrimshaw", Minimum: Normal, Mutation: true,
	Description: "Compose and publish one instrumental Scrimshaw score as a playable 24-hour Botbin link when the speaker asks for retro game music, browser-synth music, or a Scrimshaw composition. Write the score yourself. Use create_song for Suno requests. The player runs in the listener's browser. If validation returns line errors, fix the score and retry within the same request.",
	Fields: map[string]string{
		"score": "Plain-text score, without Markdown. Start with title, about, tempo (BPM), beats per bar, and steps per beat. Declare tracks as voice NAME INSTRUMENT, optionally with vol=, pan=, gate=, rev=. Example instruments: steeldrum, marimba, vibes, celesta, organ, flute, strings, pizz, fretless, synbass, chip, kick, snare, hat, conga, shaker. Define pattern NAME and each track as NAME | bar | bar |. Every bar must add up to beats × steps. Notes such as F#4, rests (.), and chords like [Dm7] take one step; each trailing dash adds one step. At beats 4 and steps 2, C4--- E4--- fills an 8-step bar. Drum lanes use x (hit), X (accent), o (ghost), and . (rest), one per step. A lone _ is a silent bar and % repeats the previous bar. Finish with play INTRO for a one-time intro and/or loop A B A to repeat. B*2 repeats twice and B+2 transposes up two semitones. Prefer a short, distinctive melody, complementary parts, and musical variation. Keep the score under 16 KiB, 24 instruments, 3 minutes, and 12,000 note starts.",
	},
}
