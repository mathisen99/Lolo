package toolspec

var PublishPage = Definition{
	Name: "publish_page", Mutation: true, Minimum: Admin,
	Description: "Publish a complete, interactive single-page website on Botbin for 24 hours. Accepts custom HTML, CSS and JavaScript for a website with its own interface. For text with code examples use create_paste. Return the confirmed viewer URL. Publish once per answer.",
	Fields: map[string]string{
		"html":         "Complete HTML document including styles and scripts. Attach events with addEventListener. External HTTPS images, fonts, media and CORS APIs work. Link bundled libraries with public HTTPS script src and stylesheets with absolute asset URLs. Prefer compact, self-contained code; dynamic imports, inline event attributes and builds are unavailable. Publish only information appropriate to share publicly.",
		"verification": Botbin.Fields["verification"],
	},
}

var PageRequest = Definition{
	Name: "request_page_approval", Gateway: true, Mutation: true, Minimum: Normal,
	Description: "Register the speaker's requested interactive Botbin page for one-time moderator approval in this channel. Returns the ID and exact brief to show the speaker; the page is built after approval.",
	Fields:      map[string]string{"brief": "A concise, self-contained description of the requested page including relevant details from the exchange."},
}
var PageReview = Definition{
	Name: "review_page_request", Gateway: true, Mutation: true, Minimum: Admin,
	Description: "Approve or decline one pending page request in this channel by its ID. Approval automatically queues a build as its original requester; report the returned status.",
	Fields:      map[string]string{"id": "The pending page request ID", "decision": "approve or decline"},
	Choices:     map[string][]string{"decision": {"approve", "decline"}},
}

// The gateway advertises browser_pages before the worker offers chunked authoring.
var BrowserPage = Definition{
	Name: PublishPage.Name, Minimum: Admin,
	Description: "Author a single interactive HTML/CSS/JavaScript page on request. A completed publication returns a 24-hour Botbin viewer URL. Append consecutive source chunks for longer documents, then publish the final chunk. Only publish material suitable for public sharing.",
	Fields:      map[string]string{"stage": "append stores a private draft chunk, publish submits the accumulated draft plus this final chunk, replace publishes this complete document in place of a draft.", "html": "Authored HTML source or the next chunk. Inline handlers, HTTPS modules, dynamic imports, CDN scripts and styles, and public CORS APIs are supported inside an isolated browser frame.", "verification": Botbin.Fields["verification"]},
	Choices:     map[string][]string{"stage": {"append", "publish", "replace"}}, AllowEmpty: []string{"html"},
}
