package toolspec

var Scrimshaw = Definition{
	Name: "create_scrimshaw", Minimum: Normal, Mutation: true,
	Description: "Play an existing Scrimshaw score or compose a new instrumental score. Botbin validates it and returns its dedicated browser music player with a play button, piano roll and track controls, available for 24 hours. For a shared track, pass its raw score link or request file handle to preserve the exact music and attribution. Inline score text is also supported. Validation returns line diagnostics. One successful player per request.",
	Fields: map[string]string{
		"score": "An exact observed public URL serving raw score text, a request file handle containing the score, or the complete UTF-8 score text. For an original composition, start with title, about, tempo (BPM), beats per bar, and steps per beat. Declare tracks as voice NAME INSTRUMENT, optionally with vol=, pan=, gate=, rev=. Example instruments: steeldrum, marimba, vibes, celesta, organ, flute, strings, pizz, fretless, synbass, chip, kick, snare, hat, conga, shaker. Define pattern NAME and each track as NAME | bar | bar |. Every bar must add up to beats × steps. Notes such as F#4, rests (.), and chords like [Dm7] take one step; each trailing dash adds one step. At beats 4 and steps 2, C4--- E4--- fills an 8-step bar. Drum lanes use x (hit), X (accent), o (ghost), and . (rest), one per step. A lone _ is a silent bar and % repeats the previous bar. Finish with play INTRO for a one-time intro and/or loop A B A to repeat. B*2 repeats twice and B+2 transposes up two semitones. For a new composition, prefer a distinctive melody, complementary parts, and musical variation. Keep the score under 16 KiB, 24 instruments, 3 minutes, and 12,000 note starts.",
	},
}
