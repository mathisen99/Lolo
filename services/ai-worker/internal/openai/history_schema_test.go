package openai

import (
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"testing"
)

func TestHistorySchemaMatchesGateway(t *testing.T) {
	grants := toolspec.Grants{toolspec.History.Name: {"self", "channel"}}
	for _, paging := range []bool{false, true} {
		tools := advertised(grants, false, v1.Request{HistoryPaging: paging})
		if len(tools) != 1 {
			t.Fatal(tools)
		}
		props := tools[0].OfFunction.Parameters["properties"].(map[string]any)
		for _, k := range []string{"view", "offset"} {
			if _, ok := props[k]; ok != paging {
				t.Fatalf("paging=%v field=%s", paging, k)
			}
		}
	}
}
