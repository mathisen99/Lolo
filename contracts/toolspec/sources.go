package toolspec

var AnswerSources = Definition{
	Name: "answer_sources", Gateway: true, Minimum: Normal,
	Description: "Retrieve the recorded public source URLs for a particular answer Lolo delivered in this channel. Use for questions about where an earlier claim came from. The result identifies the answer and may contain no recorded links. Fresh research can corroborate a claim independently.",
	Fields:      map[string]string{"message_id": "Message ID of the relevant bot reply or its original question, from conversation context or history_search. Empty uses the IRC reply target if available, otherwise the latest bot answer here."},
	AllowEmpty:  []string{"message_id"},
}
