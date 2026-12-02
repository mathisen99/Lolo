package toolspec

var Search = Definition{
	Name: "search_web", Minimum: Normal,
	Description: "Discover public sources by topic and retrieve indexed accounts. The index cannot measure a live response or establish the current contents of a specific resource. It can locate indexed passages for a known permalink when that evidence is relevant. Indexed coverage can be partial. Returns findings, citations and candidate links. A link alone does not verify a passage.",
	Fields:      map[string]string{"query": "Public question or search terms. A single query can compare related points across multiple sources. Include the exact permalink and the material to verify when investigating a specific page."},
}
