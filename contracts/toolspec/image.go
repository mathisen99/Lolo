package toolspec

var Image = Definition{
	Name: "make_image", Mutation: true, Description: "Create or edit one image only on request. Choose the model and file settings from the asker's intent. Honor explicit choices, including in follow-ups. Return the confirmed Botbin image viewer link.",
	Fields: map[string]string{
		"prompt":     "Visual instructions. Describe the motion and loop for an animation.",
		"source":     "Exact observed PNG, JPEG or WebP URL or request file handle for an edit, or none for a new image.",
		"model":      "Use default (normally Flare) for everyday images and simple edits. Choose sunburst for demanding compositions, exact lettering, tightly placed labels or edits that need precise identity or layout preservation. An explicit request for Flare, Sunburst, the fast model or the more precise model takes precedence.",
		"format":     "PNG by default. Honor the requested output file type. Use GIF for animation and SVG for explicitly vector artwork. SVG is available for new images only.",
		"size":       "default for normal size or preserving the source framing; otherwise WIDTHxHEIGHT in multiples of 16. For a landscape, portrait or wide request choose matching dimensions (e.g. 1536x1024, 1024x1536, 1536x864). Use auto for unspecified GIF frame size.",
		"quality":    "medium by default; low for quick drafts, higher when requested.",
		"background": "auto by default; transparent requires PNG, WebP or a new SVG.",
		"frames":     "default or GIF frame count (2–16) if specified. Use default for still images.",
		"frame_ms":   "default or GIF frame duration (20–2000 ms) if specified. Use default for still images.",
	}, Minimum: Normal, Operations: []Operation{{"create", Normal, "Create an image"}, {"edit", Normal, "Edit an image"}},
}
var ImageChoices = map[string][]string{
	"model":      {"default", "flare", "sunburst"},
	"format":     {"png", "jpeg", "webp", "gif", "svg"},
	"quality":    {"low", "medium", "high", "xhigh", "max"},
	"background": {"auto", "opaque", "transparent"},
}
