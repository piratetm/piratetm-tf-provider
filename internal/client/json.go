package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// FlexString is an identifier the API may send as a JSON string or number.
type FlexString string

// UnmarshalJSON accepts a string, a number or null.
func (f *FlexString) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = FlexString(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("an identifier must be a string or a number, got %s", string(b))
	}
	*f = FlexString(n.String())
	return nil
}

// String returns the identifier ("0" counts as none: "").
func (f FlexString) String() string {
	if f == "0" {
		return ""
	}
	return string(f)
}

// FlexInt is a number the API may send as a JSON number or numeric string.
type FlexInt int64

// UnmarshalJSON accepts a number, a numeric string or null.
func (f *FlexInt) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || string(b) == "null" {
		*f = 0
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return fmt.Errorf("not a number: %q", s)
		}
		*f = FlexInt(n)
		return nil
	}
	var n float64
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = FlexInt(n)
	return nil
}

// listKeys are the keys a list answer may wrap its items in.
var listKeys = []string{"items", "data", "results"}

// ExtractList returns the items of a list answer: a JSON array, or an object
// holding the array under one of keys (or items, data, results).
func ExtractList(raw []byte, keys ...string) ([]json.RawMessage, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] == '[' {
		var out []json.RawMessage
		err := json.Unmarshal(raw, &out)
		return out, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("a list answer is neither an array nor an object: %w", err)
	}
	for _, k := range append(keys, listKeys...) {
		v, ok := obj[k]
		if !ok {
			continue
		}
		v = bytes.TrimSpace(v)
		if string(v) == "null" {
			return nil, nil
		}
		if len(v) > 0 && v[0] == '[' {
			var out []json.RawMessage
			err := json.Unmarshal(v, &out)
			return out, err
		}
	}
	return nil, fmt.Errorf("a list answer has none of the keys %s", strings.Join(append(keys, listKeys...), ", "))
}

// ExtractObject returns the resource of an object answer: the object under
// the first of keys that holds one, else the answer itself.
func ExtractObject(raw []byte, keys ...string) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return raw
	}
	for _, k := range keys {
		if v, ok := obj[k]; ok {
			v = bytes.TrimSpace(v)
			if len(v) > 0 && v[0] == '{' {
				return v
			}
		}
	}
	return raw
}

// DecodeList decodes a list answer into items of T.
func DecodeList[T any](raw []byte, keys ...string) ([]T, error) {
	items, err := ExtractList(raw, keys...)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(items))
	for _, it := range items {
		var v T
		if err := json.Unmarshal(it, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// DecodeObject decodes an object answer (unwrapping keys) into T.
func DecodeObject[T any](raw []byte, keys ...string) (T, error) {
	var v T
	err := json.Unmarshal(ExtractObject(raw, keys...), &v)
	return v, err
}
