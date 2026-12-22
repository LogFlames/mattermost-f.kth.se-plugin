package httputil

import (
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}
	tests := []struct {
		name   string
		input  string
		strict bool
		ok     bool
	}{
		{"valid", `{"name":"a"}`, true, true},
		{"trailing whitespace", "{\"name\":\"a\"}\n", true, true},
		{"unknown field strict", `{"name":"a","extra":1}`, true, false},
		{"unknown field tolerant", `{"name":"a","extra":1}`, false, true},
		{"second value", `{"name":"a"} {"name":"b"}`, true, false},
		{"trailing garbage", `{"name":"a"} x`, false, false},
		{"empty", ``, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got payload
			decode := DecodeValue
			if tc.strict {
				decode = DecodeStrict
			}
			if err := decode(strings.NewReader(tc.input), &got); (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%t", err, tc.ok)
			}
		})
	}
}
