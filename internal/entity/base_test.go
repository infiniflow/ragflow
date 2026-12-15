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

// TestJSONMapRoundTripKeepsNumbers: a JSONMap or StateJSONMap written by
// Value reads back with the same numbers. runtime_state holds
// VariableAssigner results, so whole floats beyond 2^53 (2^60, 2^70) come
// back as their exact digits, and a saved DSL keeps a client's exponent
// spelling of an integer beyond 1e21 as that integer.
func TestJSONMapRoundTripKeepsNumbers(t *testing.T) {
	in := JSONMap{"globals": map[string]any{
		"env.n":     float64(1<<60) * 1024,
		"env.big":   float64(1 << 60),
		"env.id":    json.Number("1152921504606847000"),
		"env.small": float64(34359738368),
		"right":     json.Number("1.1805916207174113e+21"),
		"right_dec": json.Number("1180591620717411300000.0"),
	}}
	raw, err := in.Value()
	if err != nil {
		t.Fatal(err)
	}
	var out JSONMap
	if err := out.Scan(raw); err != nil {
		t.Fatal(err)
	}
	var state StateJSONMap
	if err := state.Scan(raw); err != nil {
		t.Fatal(err)
	}
	for name, decoded := range map[string]map[string]any{"JSONMap": out, "StateJSONMap": state} {
		globals := decoded["globals"].(map[string]any)
		for key, want := range map[string]any{
			"env.n":     json.Number("1180591620717411303424"),
			"env.big":   json.Number("1152921504606846976"),
			"right":     json.Number("1180591620717411300000"),
			"right_dec": json.Number("1180591620717411300000"),
			"env.id":    json.Number("1152921504606847000"),
			"env.small": float64(34359738368),
		} {
			if globals[key] != want {
				t.Errorf("%s: %s = %#v, want %#v (stored %s)", name, key, globals[key], want, raw)
			}
		}
	}
}

// TestJSONMapScanReadsLegacyExponentFloats: runtime_state rows written
// before exact digits hold 2^70 as 1.1805916207174113e+21; StateJSONMap
// reads that back as the float64. A DSL saved before exact digits holds the
// client's own token, so JSONMap reads the same spellings as the client's
// integer 1180591620717411300000.
func TestJSONMapScanReadsLegacyExponentFloats(t *testing.T) {
	const raw = `{"n":1.1805916207174113e+21,"dec":1180591620717411300000.0,"id":1152921504606847000,"exp":1.152921504606847e+18}`
	var state StateJSONMap
	if err := state.Scan(raw); err != nil {
		t.Fatal(err)
	}
	if state["n"] != float64(1<<60)*1024 || state["dec"] != float64(1<<60)*1024 || state["id"] != json.Number("1152921504606847000") || state["exp"] != json.Number("1152921504606847000") {
		t.Errorf("legacy runtime_state = %#v", state)
	}
	var dsl JSONMap
	if err := dsl.Scan(raw); err != nil {
		t.Fatal(err)
	}
	if dsl["n"] != json.Number("1180591620717411300000") || dsl["dec"] != json.Number("1180591620717411300000") || dsl["id"] != json.Number("1152921504606847000") || dsl["exp"] != json.Number("1152921504606847000") {
		t.Errorf("legacy DSL = %#v", dsl)
	}
}
