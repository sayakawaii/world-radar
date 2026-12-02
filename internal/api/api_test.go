package api

import (
	"testing"

	"github.com/sayakawaii/world-radar/internal/model"
)

func TestMergeFlows(t *testing.T) {
	flows := []model.Flow{
		{ID: 1, AmountUSD: 5e9, FromCountry: "SA", ToCountry: "US", CreatedAt: 10},
		{ID: 2, AmountUSD: 1e9, FromCountry: "CN", ToCountry: "HK", CreatedAt: 20},
		{ID: 3, AmountUSD: 6e9, FromCountry: "CN", ToCountry: "HK", CreatedAt: 30},
		{ID: 4, AmountUSD: 1e8, FromCountry: "JP", ToCountry: "US", CreatedAt: 40},
	}
	arcs := MergeFlows(flows, 2)
	if len(arcs) != 2 {
		t.Fatalf("limit not applied: %d", len(arcs))
	}
	if arcs[0].From != "CN" || arcs[0].AmountUSD != 7e9 || len(arcs[0].Flows) != 2 || arcs[0].Latest != 30 {
		t.Errorf("same pair should merge and rank first: %+v", arcs[0])
	}
	if arcs[0].ToLat == 0 || arcs[0].FromLon == 0 {
		t.Error("arc endpoints need coordinates")
	}
	if arcs[1].From != "SA" {
		t.Errorf("second largest pair: %+v", arcs[1])
	}
}
