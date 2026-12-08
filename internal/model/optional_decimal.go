package model

import (
	"bytes"
	"encoding/json"
)

// OptionalDecimal is a nullable decimal request field that tells absent from
// null. A wrong JSON type is kept as Invalid instead of failing the decode, so
// the service can answer it as a field error on that key.
type OptionalDecimal struct {
	Set     bool
	Value   *string
	Invalid bool
}

func (o *OptionalDecimal) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	*o = OptionalDecimal{Set: true}
	switch {
	case string(b) == "null":
	case len(b) > 0 && b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			o.Invalid = true
			return nil
		}
		o.Value = &s
	case len(b) > 0 && (b[0] == '-' || (b[0] >= '0' && b[0] <= '9')):
		s := string(b)
		o.Value = &s
	default:
		o.Invalid = true
	}
	return nil
}

// OptionalKind is the account kind request field: absent leaves Set false; a
// JSON string fills Value; null or any other type is Invalid.
type OptionalKind struct {
	Set     bool
	Value   string
	Invalid bool
}

func (o *OptionalKind) UnmarshalJSON(b []byte) error {
	*o = OptionalKind{Set: true}
	if err := json.Unmarshal(b, &o.Value); err != nil || string(bytes.TrimSpace(b)) == "null" {
		o.Value = ""
		o.Invalid = true
	}
	return nil
}
