package toolspec

var Page = Definition{Name: "read_page", Description: "Inspect a public resource by exact URL. For an observed URL, metadata reads live HTTP size and type, and raw reads a byte window of text or structured data directly from the origin. Both can work with large responses. representation_bytes is the HTTP representation size when known, sample_bytes is only the returned window. Fetch and render return extracted page text and links. Supply find for a heading, fragment ID or phrase. Follow next_cursor with the same URL and mode for the next portion of this request’s retained document. source_incomplete marks a source acquisition limit. A static fetch can indicate missing JavaScript content. Render runs the page in a browser. Access failures are reported separately from page text.", Fields: map[string]string{"url": "Absolute public HTTP or HTTPS URL", "mode": "metadata, raw, fetch or render", "find": "Heading, fragment or text to locate, or empty", "cursor": "Returned next_cursor, or empty. For raw, a zero-based byte offset is also accepted"}, AllowEmpty: []string{"find", "cursor"}, Minimum: Normal, Operations: []Operation{{"basic", Normal, "Fetch public page"}, {"rendered", Normal, "Render JavaScript"}}}

// PageTab extends the worker-side schema when the gateway grants rendered reads.
var PageTab = Definition{
	Name: Page.Name, Minimum: Page.Minimum, Operations: Page.Operations,
	Description: Page.Description + " Inspect, scroll or expand a native disclosure in a public browser tab. Screenshot captures a real PNG of the viewport or full page. PDF prints the current page. Captures return a request file handle that work_file can publish when permitted. These modes share one tab for this question. Passing a new URL navigates, and an empty URL continues the current view. Omitted asset hosts can affect appearance. Fetching the document discovers declared asset hosts for subsequent tab calls.",
	Fields: map[string]string{
		"url":    "Public HTTP(S) URL. For tab actions, empty keeps the current page.",
		"mode":   "Page reading or browser tab action",
		"find":   Page.Fields["find"] + " (fetch/render only)",
		"cursor": Page.Fields["cursor"],
		"target": "For screenshot use viewport (default) or full. For scroll use up, down, top or bottom. For expand use the exact returned section label. Otherwise empty.",
	}, AllowEmpty: []string{"url", "find", "cursor", "target"},
}
