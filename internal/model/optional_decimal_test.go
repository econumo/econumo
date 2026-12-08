package model

import (
	"encoding/json"
	"testing"
)

func TestOptionalDecimal_Unmarshal(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		body string
		want OptionalDecimal
	}{
		{"absent", `{}`, OptionalDecimal{}},
		{"null", `{"v":null}`, OptionalDecimal{Set: true}},
		{"string", `{"v":"12.5"}`, OptionalDecimal{Set: true, Value: str("12.5")}},
		{"number", `{"v":12.5}`, OptionalDecimal{Set: true, Value: str("12.5")}},
		{"bool", `{"v":true}`, OptionalDecimal{Set: true, Invalid: true}},
		{"object", `{"v":{}}`, OptionalDecimal{Set: true, Invalid: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got struct {
				V OptionalDecimal `json:"v"`
			}
			if err := json.Unmarshal([]byte(c.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.V.Set != c.want.Set || got.V.Invalid != c.want.Invalid {
				t.Fatalf("got %+v, want %+v", got.V, c.want)
			}
			if (got.V.Value == nil) != (c.want.Value == nil) || (got.V.Value != nil && *got.V.Value != *c.want.Value) {
				t.Fatalf("value = %v, want %v", got.V.Value, c.want.Value)
			}
		})
	}
}

func TestOptionalKind_Unmarshal(t *testing.T) {
	cases := []struct {
		name string
		body string
		want OptionalKind
	}{
		{"absent", `{}`, OptionalKind{}},
		{"string", `{"v":"checking"}`, OptionalKind{Set: true, Value: "checking"}},
		{"null", `{"v":null}`, OptionalKind{Set: true, Invalid: true}},
		{"number", `{"v":5}`, OptionalKind{Set: true, Invalid: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got struct {
				V OptionalKind `json:"v"`
			}
			if err := json.Unmarshal([]byte(c.body), &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.V != c.want {
				t.Fatalf("got %+v, want %+v", got.V, c.want)
			}
		})
	}
}
