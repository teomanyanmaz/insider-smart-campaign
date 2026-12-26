package segment

import (
	"slices"
	"testing"
)

func TestCitiesAreThe81Provinces(t *testing.T) {
	sorted := slices.Sorted(slices.Values(Cities))
	if unique := slices.Compact(sorted); len(Cities) != 81 || len(unique) != 81 {
		t.Errorf("got %d cities, %d of them unique, want 81", len(Cities), len(unique))
	}
}
