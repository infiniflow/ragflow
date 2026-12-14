package entity

import (
	"encoding/json"
	"testing"
)

func TestJSONMapScan(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input any
		want  map[string]any
	}{
		{"nil", nil, nil},
		{"empty string", "", nil},
		{"object bytes", []byte(`{"k":"v"}`), map[string]any{"k": "v"}},
		{"object string", `{"k":"v"}`, map[string]any{"k": "v"}},
		{"quoted object string", `"{\"k\":\"v\"}"`, map[string]any{"k": "v"}},
		{"quoted object bytes", []byte(`"{\"k\":\"v\"}"`), map[string]any{"k": "v"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var j JSONMap
			if err := j.Scan(tt.input); err != nil {
				t.Fatalf("Scan: %v", err)
			}
			if len(j) != len(tt.want) {
				t.Fatalf("got %v, want %v", j, tt.want)
			}
			for k, v := range tt.want {
				if j[k] != v {
					t.Fatalf("key %q got %v want %v", k, j[k], v)
				}
			}
		})
	}
}

// TestJSONMapScanPreservesLargeIntegers: a saved DSL keeps integer tokens
// beyond 2^53 (the save handler decodes with UseNumber), so reloading must
// not round 1152921504606847000 to 2^60. Other numbers stay float64.
func TestJSONMapScanPreservesLargeIntegers(t *testing.T) {
	for _, raw := range []string{
		`{"right":1152921504606847000,"small":1.5,"n":7,"nested":[{"id":11099848653006015581}]}`,
		`{"right":1.152921504606847e+18,"small":1.5,"n":7,"nested":[{"id":1.1099848653006015581E19}]}`,
		`{"right":1152921504606847000.0,"small":1.5,"n":7,"nested":[{"id":11099848653006015581.00}]}`,
		`"{\"right\":1152921504606847000,\"small\":1.5,\"n\":7,\"nested\":[{\"id\":11099848653006015581}]}"`,
	} {
		var j JSONMap
		if err := j.Scan(raw); err != nil {
			t.Fatalf("Scan(%s): %v", raw, err)
		}
		if j["right"] != json.Number("1152921504606847000") {
			t.Errorf("right = %#v", j["right"])
		}
		if j["small"] != 1.5 || j["n"] != float64(7) {
			t.Errorf("small/n = %#v / %#v, want float64", j["small"], j["n"])
		}
		nested, _ := j["nested"].([]any)
		if len(nested) != 1 || nested[0].(map[string]any)["id"] != json.Number("11099848653006015581") {
			t.Errorf("nested = %#v", j["nested"])
		}
	}
}

// TestJSONMapRoundTripKeepsNumbers: a JSONMap written by Value reads back
// with the same numbers. runtime_state holds VariableAssigner results, so a
// float64 equal to 2^70 (written 1.1805916207174113e+21) must come back as
// that float64, and a whole float64 below 1e21 or an exact integer must come
// back with its digits.
func TestJSONMapRoundTripKeepsNumbers(t *testing.T) {
	in := JSONMap{"globals": map[string]any{
		"env.n":     float64(1<<60) * 1024,
		"env.big":   float64(1 << 60),
		"env.id":    json.Number("1152921504606847000"),
		"env.small": float64(34359738368),
	}}
	raw, err := in.Value()
	if err != nil {
		t.Fatal(err)
	}
	var out JSONMap
	if err := out.Scan(raw); err != nil {
		t.Fatal(err)
	}
	globals := out["globals"].(map[string]any)
	for key, want := range map[string]any{
		"env.n":     float64(1<<60) * 1024,
		"env.big":   json.Number("1152921504606846976"),
		"env.id":    json.Number("1152921504606847000"),
		"env.small": float64(34359738368),
	} {
		if globals[key] != want {
			t.Errorf("%s = %#v, want %#v (stored %s)", key, globals[key], want, raw)
		}
	}
}
