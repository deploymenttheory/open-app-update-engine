package registry

import "testing"

func TestGlobOverlap(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		want        bool
	}{
		{"", "", true},
		{"*", "", true},
		{"*a", "", false},
		{"Éditeur*Pro", "ÉditeurPro", true},
		{"A*Z", "*中*", true},
		{"One*", "one*", false},
		{"*Pro", "*Plus", false},
	} {
		if globOverlap(tc.left, tc.right) != tc.want || globOverlap(tc.right, tc.left) != tc.want {
			t.Errorf(
				"overlap of %q and %q should be %v in either order",
				tc.left,
				tc.right,
				tc.want,
			)
		}
	}
}
