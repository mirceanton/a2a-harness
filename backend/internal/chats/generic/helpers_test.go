package generic

import "encoding/json"

// equalJSON compares two values by their JSON form (the metadata is built from typed slices).
func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
