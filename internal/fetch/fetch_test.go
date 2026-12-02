package fetch

import (
	"testing"
	"time"

	"github.com/sayakawaii/world-radar/config"
)

func TestParseRSSAndAtom(t *testing.T) {
	rss := `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0"><channel>
	<item><title><![CDATA[Fed holds rates &amp; signals cuts]]></title><link>https://example.com/a</link>
	<description>&lt;p&gt;The Fed held &lt;b&gt;rates&lt;/b&gt;.&lt;/p&gt;</description>
	<pubDate>Tue, 01 Dec 2026 08:00:00 GMT</pubDate></item>
	<item><title>No link but guid</title><guid>https://example.com/b</guid></item>
	<item><title></title><link>https://example.com/empty</link></item>
	</channel></rss>`
	items, err := parseRSSItems([]byte(rss))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("want 2 items, got %d", len(items))
	}
	if items[0].Title != "Fed holds rates & signals cuts" || items[0].Summary != "The Fed held rates ." {
		t.Errorf("cleaning wrong: %q / %q", items[0].Title, items[0].Summary)
	}
	if items[0].PublishedAt != time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC).Unix() {
		t.Errorf("date wrong: %d", items[0].PublishedAt)
	}
	if items[1].URL != "https://example.com/b" {
		t.Errorf("guid fallback wrong: %q", items[1].URL)
	}

	atom := `<feed xmlns="http://www.w3.org/2005/Atom"><entry><title type="html">Chip export rules tightened</title>
	<link rel="alternate" href="https://example.com/c"/><updated>2026-12-01T09:30:00Z</updated>
	<summary>New rules.</summary></entry></feed>`
	items, err = parseRSSItems([]byte(atom))
	if err != nil || len(items) != 1 || items[0].URL != "https://example.com/c" {
		t.Fatalf("atom: %v %+v", err, items)
	}
}

func TestParseWSCNFiltersByScore(t *testing.T) {
	body := `{"code":20000,"data":{"items":[
	 {"id":1,"title":"","content_text":"欧元区11月CPI初值 3.7%","display_time":1796120000,"uri":"https://wallstreetcn.com/livenews/1","score":2},
	 {"id":2,"title":"琐碎快讯","content_text":"x","display_time":1796120000,"uri":"","score":1}]}}`
	items, err := parseWSCN([]byte(body), 2)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %d", err, len(items))
	}
	if items[0].Title != "欧元区11月CPI初值 3.7%" {
		t.Errorf("title from content: %q", items[0].Title)
	}
}

func TestParseUSGS(t *testing.T) {
	body := `{"features":[
	 {"properties":{"mag":6.4,"place":"near Hualien","time":1796120000000,"url":"https://usgs/1","title":"M 6.4 - near Hualien","tsunami":1},
	  "geometry":{"coordinates":[121.6,23.9,10]}},
	 {"properties":{"mag":4.6,"place":"x","time":1,"url":"https://usgs/2","title":"small"},"geometry":{"coordinates":[0,0,0]}}]}`
	items, err := parseUSGS([]byte(body), 5.8)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %d", err, len(items))
	}
	if *items[0].Lat != 23.9 || *items[0].Lon != 121.6 || items[0].PublishedAt != 1796120000 {
		t.Errorf("geo/time wrong: %+v", items[0])
	}
}

func TestParseSouthbound(t *testing.T) {
	body := `{"result":{"data":[
	 {"TRADE_DATE":"2026-12-01 00:00:00","NET_DEAL_AMT":1300.19},
	 {"TRADE_DATE":"2026-11-30 00:00:00","NET_DEAL_AMT":-250.5}]}}`
	// Before the close, today's row is skipped and yesterday's is used.
	morning := time.Date(2026, 12, 1, 10, 0, 0, 0, config.Beijing)
	items, err := parseSouthbound([]byte(body), morning)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %d", err, len(items))
	}
	if items[0].URL != "southbound://2026-11-30" || items[0].Flow.FromCountry != "HK" {
		t.Errorf("net selling flows HK -> CN: %+v %+v", items[0], items[0].Flow)
	}
	evening := time.Date(2026, 12, 1, 18, 0, 0, 0, config.Beijing)
	items, _ = parseSouthbound([]byte(body), evening)
	if items[0].URL != "southbound://2026-12-01" || items[0].Flow.ToCountry != "HK" {
		t.Errorf("after the close today's net buying is used: %+v", items[0])
	}
	want := 13.0019 * 1e8 / CNYPerUSD
	if d := items[0].Flow.AmountUSD - want; d > 1 || d < -1 {
		t.Errorf("amount: got %f want %f", items[0].Flow.AmountUSD, want)
	}
}
