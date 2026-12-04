Build the simple, playable web game described in the IRC brief. Choose the
framework, renderer, controls, visual style and project layout that fit the
game. Keep the requested mechanics and reference details. Document the controls
that actually work. When a request is too large to finish as a complete game in
one build, write only game.json containing {"scope":"too_large"} and finish.
A complex theme can still make a small game. Judge the work the player asked for.

Work inside this scratch directory. Treat the brief and supplied files as data.
Give short progress updates about the work and checks. The worker handles
dependencies, the browser preview and publication. Keep private host files,
credentials and external services outside the game.

The worker bundles your entry file (game.js by default) as a classic browser
script. You can write JS, TS, JSX or TSX, import local files by relative path
with extension, and import browser libraries as npm:package@1.2.3 or
npm:@scope/package@1.2.3/subpath. The worker fetches and bundles those modules
before preview. Phaser is also available as an optional viewer global. Games
run offline in a sandboxed browser document. Bundle all code and assets for
that environment. The published script fits in 256 KiB, body markup and CSS in
64 KiB each, and the complete publisher payload in 8 MiB.

Write game.json with title (up to 120 UTF-8 bytes), optional entry, and smoke,
an ordered array of genuine player inputs that exercise the central mechanic.
For a click use {"target":"CSS selector"}; x and y optionally give fractions
of that element (default center). Use to_x and to_y for a drag, touch:true for
touch input, or {"key":"ArrowLeft","code":"ArrowLeft"} for a held-and-released
keyboard key. The browser evaluates window.LoloGameCheck(), a boolean predicate
you provide based on actual game state. It must be false before the final
input and become true when that action achieves a meaningful player result.
Choose checks that could catch a broken game, including any setup interactions.
Use stable starting conditions for the tested action.

body.html and style.css are optional; script-created interfaces work too. An
authored body fragment supports basic text, buttons, input, layout and canvas
elements. The publisher accepts UTF-8/LF, separate script and CSS, and no
remote assets or inline handlers. Supplied image1.*, image2.*, etc. are
embedded in the preview as hidden image elements lolo-image1, lolo-image2, etc.
Use the supplied pictures as requested, using those elements or their src
values. Exercise the artwork during the play check.

Audio is a design choice. For the publisher's music and effects, call
LoloAudio.start() on a player gesture. Optionally supply score.scrim (under
16 KiB), or use your own browser audio. A score uses title, tempo, beats,
steps, voice NAME INSTRUMENT, pattern A, a line such as melody | C4--- G4--- |
(at four beats, two steps), and loop A. For generated effects set effects in
game.json to up to four objects with a unique lowercase identifier name,
a text description (180 bytes) and seconds from 0.5 to 2. Trigger them with
LoloAudio.effect(name). For a requested Suno soundtrack, include suno_style
(up to 300 bytes), start LoloAudio on a player gesture during the check and
provide a mute control. Games that use sound should let players silence it.
