// Package toolspec defines Lolo's model functions and their access rules.
package toolspec

type Definition struct {
	Name, Description string
	Fields            map[string]string
	Choices           map[string][]string
	AllowEmpty        []string // Required string fields that also accept an empty value.
	Minimum           Level
	Operations        []Operation
	Gateway           bool     // Executes through the authenticated gateway, including async IRC lookups.
	Mutation          bool     // Can change durable state.
	ReadOnlyActions   []string // Actions that do not change state in a mixed read/write tool.
}

var All = []Definition{MarketData, TradingGame, Search, Source, TaskActivity, RevisePage, RevisionRequest, Notes, PageStatus, Files, Transcript, YouTubeSearch, YouTubeLookup, YouTubeComments, Page, Botbin, PublishPage, PageRequest, PageReview, Image, Song, Scrimshaw, CreateGame, GameTask, Python, Attachment, Spending, History, AddressReply, AnswerSources, Clock, Room, Owner, Whois, IgnoreList, ChannelChange, RoleChange, PolicyList, PolicyChange, Reports, Reminders, ReadFeed, NewsArchive, FeedWatches, Preferences, ChannelRules, Delegate, ModelInfo, ModelSettings, ReplyProtection, BotStatus, HostBash, HostImage}

// Legacy is used only with the original gateway during a rolling update.
var Legacy = []Definition{LegacyHistory, Clock, Room, Owner, Whois}
