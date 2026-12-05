package toolspec

import "maps"

var Notes = Definition{Name: "manage_notes", Gateway: true, Minimum: Normal, Mutation: true, ReadOnlyActions: []string{"list", "find"}, Description: "Look up shared channel notes or bookmarks when relevant to the question. Read personal notes only when the author asks for them, and share only what they request in public IRC. Personal scope is the default and belongs to the verified author in this network and channel. Saving, changing or deleting a note requires an explicit request. Only its author or a moderator of a shared note can change it.", Fields: map[string]string{"action": "save, list, find, update, or forget", "scope": "personal (default) or channel", "id": "Note ID for update or forget, otherwise empty", "text": "Text or URL to save or replace, search phrase to find, otherwise empty"}, Choices: map[string][]string{"scope": {"personal", "channel"}}, Operations: []Operation{{"save", Normal, "Save a note"}, {"list", Normal, "List notes"}, {"find", Normal, "Search notes"}, {"update", Normal, "Update a note"}, {"forget", Normal, "Delete a note"}}}
var NetworkNotes = func() Definition {
	d := Notes
	d.Description = "List or find the verified asker's personal notes and bookmarks across all channels on this IRC network when they ask. Shared notes are visible in the current channel. Results include note IDs, text and the channel where each was saved. Share only the details requested in the public reply. Save, update or forget a note only on explicit request in its original channel. Only the author or a moderator of a shared note can change it."
	d.Fields = maps.Clone(d.Fields)
	d.Fields["channel"] = "For a personal list or find, leave empty to include all channels. Set a channel name only if the asker specifies one. Empty for other operations and shared notes."
	d.Fields["id"] = "On list or find, empty on the first page or next_before from the previous page. Note ID for update or forget. Empty for save."
	return d
}()

var PageStatus = Definition{Name: "page_request_status", Gateway: true, Minimum: Normal, Description: "Look up your own interactive page requests in this room, including decisions and confirmed publications. Moderators can list pending requests here.", Fields: map[string]string{"action": "own or pending", "id": "Optional numeric request ID, or empty"}, Operations: []Operation{{"own", Normal, "Own requests"}, {"pending", Admin, "Pending requests in this room"}}}
