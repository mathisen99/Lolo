package toolspec

var Room = Definition{Gateway: true, Minimum: Normal, Operations: []Operation{{"list", Normal, "List the channel roster."}, {"member", Normal, "Check one nick's membership."}}, Name: "channel_state", Description: "Read current network, nick, channel, topic and member count. List members in pages, or check one exact nick.", Fields: map[string]string{"nick": "Exact nick to check or empty", "after": "Last nick from previous page or empty"}}
