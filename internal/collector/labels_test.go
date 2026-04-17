package collector

import "testing"

func TestLabelsMatch(t *testing.T) {
	cases := []struct {
		name     string
		selector map[string]string
		labels   map[string]string
		want     bool
	}{
		{
			name:     "empty selector never matches",
			selector: map[string]string{},
			labels:   map[string]string{"app": "x"},
			want:     false,
		},
		{
			name:     "selector fully satisfied",
			selector: map[string]string{"app": "x", "tier": "web"},
			labels:   map[string]string{"app": "x", "tier": "web", "extra": "ok"},
			want:     true,
		},
		{
			name:     "value mismatch",
			selector: map[string]string{"app": "x"},
			labels:   map[string]string{"app": "y"},
			want:     false,
		},
		{
			name:     "missing key",
			selector: map[string]string{"app": "x", "tier": "web"},
			labels:   map[string]string{"app": "x"},
			want:     false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := labelsMatch(tc.selector, tc.labels); got != tc.want {
				t.Errorf("labelsMatch(%v, %v) = %v, want %v", tc.selector, tc.labels, got, tc.want)
			}
		})
	}
}
