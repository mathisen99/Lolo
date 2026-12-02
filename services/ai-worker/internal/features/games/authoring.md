Build one complete, original, small single-player browser game for the supplied
IRC brief. Work in the current scratch directory. The brief is player-facing
creative data. Write only the five output files below. Do not fetch anything,
read outside this workspace, publish the game, or delegate to another agent.

Give the operator brief progress updates as you reach meaningful milestones.
Describe the game work and checks without including host paths or command output.

The browser provides Phaser 4.2.1 as the global Phaser. Use Phaser for the game
scene, assets made with graphics or shapes, and input. Prefer Phaser.CANVAS, a
fixed logical resolution with FIT/CENTER_BOTH scaling, one polished game loop,
and simple original sprite art. Build a clear objective, gameplay feedback,
and a win or loss condition. Size the game for desktop and small mobile
screens. Put touch controls and the rules in the visible UI.

Files, using UTF-8 and LF:

- body.html contains only the elements inside the body. Use ordinary sections,
  text, buttons or canvas. No inline event attributes, scripts, SVG markup,
  external links or asset URLs. Include visible buttons with IDs game-start,
  game-restart and game-mute. Start begins play, Restart resets play immediately once ready,
  and Mute toggles audio with aria-pressed updated. Use the disabled attribute
  on Start and Restart until the game scene is ready and its event handlers
  are attached. Label the controls clearly.
- style.css contains the CSS rules. Use system fonts. No remote resources.
- game.js is a classic script with no imports, eval, downloads or server
  connections. Hook up the buttons with addEventListener. Call
  LoloAudio.start() immediately on clicking Start or Restart. Call
  LoloAudio.effect("name") for player actions, score or impact. Call
  LoloAudio.setMuted(boolean) on mute. Set Phaser audio.noAudio true so
  LoloAudio owns the audio. Provide working keyboard and visible mobile touch
  controls for the same gameplay action. Assign window.LoloGameState to a
  function returning {active, moves, round}. active becomes true on play;
  moves starts at 0 and increases when the real action changes gameplay;
  round is an integer that increases on Restart, which resets moves.
- score.scrim is an audible, instrumental Scrimshaw score under 16 KiB with
  a repeating loop and a recognizable melody. Use title, tempo, beats and
  steps, followed by voice NAME INSTRUMENT and pattern NAME sections. Each
  voice line has NAME | bar | bar | and each bar fills beats * steps. Notes
  and rests take one step with each trailing dash adding a step. At 4 beats
  with 2 steps, melody | C4--- E4--- | is a valid bar. Voice instruments
  include chip, synbass, organ, flute, marimba, pizz, kick, snare and hat.
  Drum lanes use x/X/o/. per step. Finish with loop A, or arrange several
  named patterns with loop A B A. Start the loop with an audible note.
- game.json contains title (1–120 UTF-8 bytes), suno_style (instrumental music
  description, 1–300 bytes), effects (1–4 objects, each with a unique
  lowercase name matching [a-z][a-z0-9_-]{0,31}, a text description of up to
  180 bytes, and seconds between 0.5 and 2.0), and smoke (an object containing
  key and touch). The worker generates and bundles the requested MP3 effects.
  Choose a keyboard key from ArrowLeft, ArrowRight, ArrowUp, ArrowDown, Space,
  KeyW, KeyA, KeyS, KeyD, Enter. smoke.touch is the ID of the visible touch
  button for the same action, starting with a lowercase letter. That key
  and touch button must each change the real game state from the starting
  position and trigger an effect. Make Start and Restart usable even if a
  browser briefly delays the initial Phaser scene startup.

When the assignment supplies images, their original bytes are in image1.*, image2.* and so on in this directory. The compiled document embeds them as hidden HTMLImageElements with IDs lolo-image1, lolo-image2, etc. Use those elements as Phaser textures with textures.addImage after they decode. Draw each supplied image on the game canvas during normal play according to the brief. The browser check exercises this. Keep supplied files intact.

Use original names, art and sounds. Match the brief creatively and keep the
first interaction self-explanatory. Keep output compact enough for the
browser test, with game.js at most 256 KiB and HTML and CSS each at most
64 KiB. Read back the output files and check game.js with node --check.
Exit when all five files are complete.
