package toolspec

var Attachment = Definition{Name: "read_attachment", Description: "Look at the actual contents of an image, PDF, text or office document linked in this channel. Use for visual or document questions, including follow-ups to an earlier link. Supply an exact shared URL and a focused question.", Fields: map[string]string{"url": "Exact observed public attachment URL or request file handle", "question": "What to inspect in the file"}, Minimum: Normal}
