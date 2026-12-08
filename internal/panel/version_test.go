package panel

import "testing"

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.7.2", "0.7.1", 1},
		{"0.7.1", "0.7.1", 0},
		{"0.7.0", "0.7.1", -1},
		{"1.0.0", "0.9.9", 1},
		{"v0.7.1", "0.7.1", 0},
	}
	for _, test := range cases {
		if got := compareVersions(test.a, test.b); got != test.want {
			t.Fatalf("compareVersions(%q, %q) = %d, want %d", test.a, test.b, got, test.want)
		}
	}
}
