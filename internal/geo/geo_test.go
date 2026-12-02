package geo

import "testing"

func TestResolve(t *testing.T) {
	cases := []struct {
		name     string
		code     string
		lat, lon float64
		wantLat  float64
		wantOK   bool
	}{
		{"point inside the country is kept", "JP", 35.68, 139.69, 35.68, true},
		{"point far outside the country falls back to the centroid", "JP", 40.7, -74.0, 36.2, true},
		{"missing point uses the centroid", "UA", 0, 0, 48.4, true},
		{"unknown country with a valid point keeps the point", "", 10, 20, 10, true},
		{"nothing usable", "", 0, 0, 0, false},
		{"out of range point with unknown code", "ZZ", 200, 500, 0, false},
	}
	for _, c := range cases {
		lat, _, ok := Resolve(c.code, c.lat, c.lon)
		if ok != c.wantOK || (ok && lat != c.wantLat) {
			t.Errorf("%s: got (%v, %v) want (%v, %v)", c.name, lat, ok, c.wantLat, c.wantOK)
		}
	}
}

func TestTableLoaded(t *testing.T) {
	for _, code := range []string{"US", "CN", "HK", "TW", "EU", "SA", "IL"} {
		if _, ok := Lookup(code); !ok {
			t.Errorf("missing %s", code)
		}
	}
	if len(countries) < 150 {
		t.Errorf("table looks truncated: %d entries", len(countries))
	}
}

func TestDistance(t *testing.T) {
	// Shanghai to Beijing is about 1070 km.
	d := Distance(31.23, 121.47, 39.90, 116.40)
	if d < 1000 || d > 1150 {
		t.Errorf("Shanghai-Beijing distance off: %.0f", d)
	}
}
