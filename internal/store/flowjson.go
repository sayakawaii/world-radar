package store

import (
	"encoding/json"

	"github.com/sayakawaii/world-radar/internal/model"
)

func encodeFlow(f *model.Flow) string {
	b, _ := json.Marshal(f)
	return string(b)
}

func decodeFlow(s string) *model.Flow {
	var f model.Flow
	if json.Unmarshal([]byte(s), &f) != nil {
		return nil
	}
	return &f
}
