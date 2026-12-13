package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// Error is a non-2xx answer of the API.
//
// The platform answers {"error": {"code", "message", "fields"}}; answers the
// cloud proxy passes through from the infrastructure layer may carry
// {"error": "text"} or {"message": "text"} instead. Both are read.
type Error struct {
	StatusCode int
	Code       string
	Message    string
	// Fields are per-field validation messages (field → message).
	Fields map[string]string
	Method string
	Path   string
}

func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: HTTP %d", e.Method, e.Path, e.StatusCode)
	if e.Code != "" {
		fmt.Fprintf(&b, " %s", e.Code)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	if len(e.Fields) > 0 {
		keys := make([]string, 0, len(e.Fields))
		for k := range e.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+": "+e.Fields[k])
		}
		fmt.Fprintf(&b, " (%s)", strings.Join(parts, "; "))
	}
	return b.String()
}

func decodeError(method, path string, status int, body []byte) *Error {
	e := &Error{StatusCode: status, Method: method, Path: path}
	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Code    string          `json:"code"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		var structured struct {
			Code    string            `json:"code"`
			Message string            `json:"message"`
			Fields  map[string]string `json:"fields"`
		}
		var text string
		switch {
		case len(envelope.Error) > 0 && json.Unmarshal(envelope.Error, &structured) == nil && (structured.Code != "" || structured.Message != ""):
			e.Code, e.Message, e.Fields = structured.Code, structured.Message, structured.Fields
		case len(envelope.Error) > 0 && json.Unmarshal(envelope.Error, &text) == nil:
			e.Message = text
		case envelope.Message != "":
			e.Message = envelope.Message
		}
		if e.Code == "" {
			e.Code = envelope.Code
		}
	}
	if e.Message == "" {
		text := strings.TrimSpace(string(body))
		if len(text) > 512 {
			text = text[:512] + "…"
		}
		if text == "" || strings.HasPrefix(text, "<") {
			text = http.StatusText(status)
		}
		e.Message = text
	}
	return e
}

// AsError returns the API error inside err.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// IsNotFound reports a 404 answer.
func IsNotFound(err error) bool {
	e, ok := AsError(err)
	return ok && e.StatusCode == http.StatusNotFound
}

// IsConflict reports a 409 answer.
func IsConflict(err error) bool {
	e, ok := AsError(err)
	return ok && e.StatusCode == http.StatusConflict
}

// HasCode reports an API error with the code.
func HasCode(err error, code string) bool {
	e, ok := AsError(err)
	return ok && e.Code == code
}
