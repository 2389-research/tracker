// ABOUTME: Pins the semantics of the map-attribute readers moved out of the
// ABOUTME: root tracker package (#450): absent, unparseable, non-positive → 0/false.
package attrs

import (
	"testing"
	"time"
)

func TestPositiveInt(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
		key  string
		want int
	}{
		{"positive", map[string]string{"k": "42"}, "k", 42},
		{"absent key", map[string]string{}, "k", 0},
		{"nil map", nil, "k", 0},
		{"unparseable", map[string]string{"k": "abc"}, "k", 0},
		{"zero", map[string]string{"k": "0"}, "k", 0},
		{"negative", map[string]string{"k": "-5"}, "k", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PositiveInt(c.m, c.key); got != c.want {
				t.Errorf("PositiveInt(%v, %q) = %d, want %d", c.m, c.key, got, c.want)
			}
		})
	}
}

func TestPositiveDuration(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
		key  string
		want time.Duration
	}{
		{"positive", map[string]string{"k": "15m"}, "k", 15 * time.Minute},
		{"absent key", map[string]string{}, "k", 0},
		{"nil map", nil, "k", 0},
		{"unparseable", map[string]string{"k": "soon"}, "k", 0},
		{"zero", map[string]string{"k": "0s"}, "k", 0},
		{"negative", map[string]string{"k": "-1s"}, "k", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := PositiveDuration(c.m, c.key); got != c.want {
				t.Errorf("PositiveDuration(%v, %q) = %v, want %v", c.m, c.key, got, c.want)
			}
		})
	}
}

func TestBool(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
		key  string
		want bool
	}{
		{"true", map[string]string{"k": "true"}, "k", true},
		{"false", map[string]string{"k": "false"}, "k", false},
		{"absent key", map[string]string{}, "k", false},
		{"nil map", nil, "k", false},
		{"unparseable", map[string]string{"k": "maybe"}, "k", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Bool(c.m, c.key); got != c.want {
				t.Errorf("Bool(%v, %q) = %v, want %v", c.m, c.key, got, c.want)
			}
		})
	}
}
