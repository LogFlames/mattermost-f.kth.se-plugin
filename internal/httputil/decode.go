// Package httputil holds request and response decoding shared by plugins.
package httputil

import (
	"encoding/json"
	"errors"
	"io"
)

var errTrailingData = errors.New("unexpected data after JSON value")

// DecodeStrict decodes exactly one JSON value, rejecting unknown fields and trailing data.
// Bound the input with http.MaxBytesReader or io.LimitReader.
func DecodeStrict(r io.Reader, v any) error {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	return decodeOne(decoder, v)
}

// DecodeValue decodes exactly one JSON value and rejects trailing data. Unknown fields are
// ignored so a client tolerates additive changes from the service it calls.
func DecodeValue(r io.Reader, v any) error {
	return decodeOne(json.NewDecoder(r), v)
}

func decodeOne(decoder *json.Decoder, v any) error {
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return errTrailingData
	}
	return nil
}
