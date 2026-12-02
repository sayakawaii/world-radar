package classify

import "testing"

func TestParseResultsToleratesMessyOutput(t *testing.T) {
	content := "```json\n" + `{"results": [
	  {"i": 0, "event": null, "title": "美联储维持利率不变", "summary": "s", "category": "MACRO",
	   "importance": "4", "relevance": 2, "country": "us", "lat": 38.9, "lon": -77.0, "nature": "fact",
	   "flow": null},
	  {"i": 1, "skip": true},
	  {"i": 1, "title": "duplicate index is ignored", "importance": 5},
	  {"i": 7, "title": "out of range is ignored"},
	  {"i": 2, "title": "沙特PIF投资美国AI公司", "category": "bogus", "importance": 9, "relevance": -1,
	   "country": "USA", "nature": "maybe",
	   "flow": {"amount_usd": "5000000000", "from": "sa", "to": "US", "type": "Investment", "label": "PIF 投资"}},
	  {"i": 3, "title": "bad flow", "importance": 3,
	   "flow": {"amount_usd": 100, "from": "CN", "to": "CN", "type": "investment"}}
	]}` + "\n```"
	rs, err := ParseResults(content, 4)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 4 {
		t.Fatalf("want 4 results, got %d", len(rs))
	}
	r0 := rs[0]
	if r0.Category != "macro" || r0.Importance != 4 || r0.Country != "US" || r0.Event != nil {
		t.Errorf("r0 normalised wrong: %+v", r0)
	}
	if !rs[1].Skip {
		t.Error("r1 should be skipped")
	}
	r2 := rs[2]
	if r2.Category != "other" || r2.Importance != 5 || r2.Relevance != 0 || r2.Country != "" || r2.Nature != "fact" {
		t.Errorf("r2 clamping wrong: %+v", r2)
	}
	if r2.Flow == nil || r2.Flow.From != "SA" || r2.Flow.Type != "investment" || float64(r2.Flow.AmountUSD) != 5e9 {
		t.Errorf("r2 flow wrong: %+v", r2.Flow)
	}
	if rs[3].Flow != nil {
		t.Error("a flow inside one country is dropped")
	}
}

func TestParseResultsBareArrayAndProse(t *testing.T) {
	rs, err := ParseResults(`[{"i":0,"title":"x","importance":2}]`, 1)
	if err != nil || len(rs) != 1 {
		t.Fatalf("bare array: %v %d", err, len(rs))
	}
	rs, err = ParseResults(`Here you go: {"results":[{"i":0,"title":"x","importance":2}]} hope it helps`, 1)
	if err != nil || len(rs) != 1 {
		t.Fatalf("prose around JSON: %v %d", err, len(rs))
	}
	if _, err := ParseResults("not json at all", 1); err == nil {
		t.Fatal("garbage should be an error")
	}
}

func TestMissingTitleMeansSkip(t *testing.T) {
	rs, _ := ParseResults(`{"results":[{"i":0,"importance":5}]}`, 1)
	if len(rs) != 1 || !rs[0].Skip {
		t.Fatal("a result without a title cannot become an event")
	}
}
