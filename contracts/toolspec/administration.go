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
	Description: "Set an IRC identity's network-wide role. This tool version cannot fulfill a grant limited to one channel. When a moderator identifies a nick as a bot for Lolo to ignore, assign ignored. Their public messages stay in channel history and their mentions cannot start a request. Assign normal to unignore. Use delete to remove an assignment. An admin can manage ordinary identities. Only the owner can change admin status. The owner is protected.",
	Fields:      map[string]string{"nick": "Target nickname; the gateway resolves the identity", "role": "ignored, normal, admin or delete"},
}
var PolicyList = Definition{Name: "list_tool_permissions", Gateway: true, Minimum: OwnerOnly, Description: "Read the current tool and operation permissions, rule names and supported changes."}
var PolicyChange = Definition{Name: "change_tool_permission", Gateway: true, Mutation: true, Minimum: OwnerOnly, Description: "Change one named tool access rule at the owner's request. Look up rule names with list_tool_permissions.", Fields: map[string]string{"rule": "Tool name or tool.operation", "level": "normal, admin, owner, off or default"}}

var ScopedRoleChange = Definition{
	Name: RoleChange.Name, Gateway: true, Mutation: true, Minimum: Admin,
	Description: "Manage bot roles for verified IRC identities. Grant admin for the current or named channel by default. A channel admin may moderate rules, shared notes, pages and feed watches there. A network admin can act across this IRC network. Grant network admin only when the owner explicitly requests network-wide access. Set only_channel when the owner wants all of this identity's admin rights restricted to one channel. Channel normal or delete removes that channel's grant. Network normal or delete clears all admin rights for the identity. Ignore and unignore are network-wide. The owner is protected.",
	Fields: map[string]string{
		"nick":    "Target nickname resolved by the gateway.",
		"role":    "admin to grant admin, normal to revoke or unignore, ignored to ignore, delete to remove an assignment.",
		"scope":   "channel for one grant, only_channel to replace all admin grants with this one, network for an explicit network-wide assignment or ignore/unignore.",
		"channel": "Empty for the current channel or a network assignment. Otherwise the exact target channel, including its prefix.",
	},
	Choices: map[string][]string{"scope": {"channel", "only_channel", "network"}, "role": {"admin", "normal", "ignored", "delete"}},
}
