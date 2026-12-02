package toolspec

var IgnoreList = Definition{
	Name: "list_ignored_users", Gateway: true, Minimum: Admin,
	Description: "Read the actual nicknames on Lolo's saved ignore list for this IRC network, including offline people and bots. Entries apply to verified identities. Returns next_after if more nicknames are available.",
	Fields:      map[string]string{"after": "Exclusive nickname cursor from previous page, or empty for the first page"},
}
var ChannelChange = Definition{
	Name: "change_channel", Gateway: true, Mutation: true, Minimum: Admin,
	Description: "Request that Lolo join or leave a channel and persist that membership preference. Only on the asker's own request. Report pending server acknowledgement accurately.",
	Fields:      map[string]string{"action": "join or leave", "channel": "One exact IRC channel, including its channel prefix"},
}
var RoleChange = Definition{
	Name: "change_user_role", Gateway: true, Mutation: true, Minimum: Admin,
	Description: "Set an IRC identity's role. When a moderator identifies a nick as a bot for Lolo to ignore, assign ignored. Their public messages stay in channel history and their mentions cannot start a request. Assign normal to unignore. Use delete to remove an assignment. An admin can manage ordinary identities. Only the owner can change admin status. The owner is protected.",
	Fields:      map[string]string{"nick": "Target nickname; the gateway resolves the identity", "role": "ignored, normal, admin or delete"},
}
var PolicyList = Definition{Name: "list_tool_permissions", Gateway: true, Minimum: OwnerOnly, Description: "Read the current tool and operation permissions, rule names and supported changes."}
var PolicyChange = Definition{Name: "change_tool_permission", Gateway: true, Mutation: true, Minimum: OwnerOnly, Description: "Change one named tool access rule at the owner's request. Look up rule names with list_tool_permissions.", Fields: map[string]string{"rule": "Tool name or tool.operation", "level": "normal, admin, owner, off or default"}}
