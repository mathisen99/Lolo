package toolspec

var ReplyProtection = Definition{Name: "reply_protection", Minimum: Admin, Gateway: true, Mutation: true, ReadOnlyActions: []string{"list"}, Description: "Inspect automatic spam and reply-loop pauses. Clear a temporary pause for a verified nick when a moderator requests it. The persistent ignored-user list is separate.", Fields: map[string]string{"action": "list or clear", "nick": "Current nick to clear, empty when listing"}, Choices: map[string][]string{"action": {"list", "clear"}}}
